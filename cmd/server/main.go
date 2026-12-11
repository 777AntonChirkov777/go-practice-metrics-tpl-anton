package main

import (
	"context"
	"crypto/rsa"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"practice/internal/audit"
	"practice/internal/buildinfo"
	config "practice/internal/config"
	"practice/internal/db"
	"practice/internal/dbstore"
	"practice/internal/encryption"
	"practice/internal/filestore"
	"practice/internal/grpcserver"
	"practice/internal/handler"
	"practice/internal/logger"
	"practice/internal/server"
	"practice/internal/shutdown"
	"practice/internal/storage"
	"practice/internal/subnet"
	"practice/migrations"

	"go.uber.org/zap"
	"google.golang.org/grpc"
)

const (
	dbStartupTimeout = 2 * time.Second
	shutdownTimeout  = 5 * time.Second

	handlersDrainTimeout = time.Second
)

var (
	buildVersion string
	buildDate    string
	buildCommit  string
)

func main() {
	buildinfo.Print(os.Stdout, buildVersion, buildDate, buildCommit)

	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.GetServerConfig(os.Args[1:])
	if err != nil {
		return fmt.Errorf("error configuration: %w", err)
	}

	// Уровень зафиксирован: по заданию все сообщения логгера — Info.
	if err := logger.Initialize("info"); err != nil {
		return fmt.Errorf("error logger initialization: %w", err)
	}
	defer logger.Sync()

	var privateKey *rsa.PrivateKey
	if cfg.CryptoKey != "" {
		privateKey, err = encryption.LoadPrivateKey(cfg.CryptoKey)
		if err != nil {
			return fmt.Errorf("error crypto key: %w", err)
		}
	}

	trustedSubnet, err := subnet.Parse(cfg.TrustedSubnet)
	if err != nil {
		return fmt.Errorf("error trusted subnet: %w", err)
	}

	var grpcLis net.Listener
	if cfg.GRPCAddress != "" {
		grpcLis, err = net.Listen("tcp", cfg.GRPCAddress)
		if err != nil {
			return fmt.Errorf("error grpc listen: %w", err)
		}
		defer grpcLis.Close()

		if cfg.Key != "" || cfg.CryptoKey != "" {
			logger.Log.Info("key and crypto-key are not applied to gRPC")
		}
	}

	ctx, stop := shutdown.NotifyContext(context.Background())
	defer stop()

	auditor, err := buildAuditor(cfg)
	if err != nil {
		return fmt.Errorf("error audit configuration: %w", err)
	}
	auditor.Start()

	var pinger handler.Pinger
	conn, err := db.New(cfg.DatabaseDSN)
	if err != nil {
		logger.Log.Info("database open failed", zap.Error(err))
	} else if conn != nil {
		defer conn.Close()
		pinger = conn
	}

	metricStore, onShutdown := buildStorage(ctx, cfg, conn)

	r := server.NewRouter(metricStore, auditor, pinger, cfg.Key, privateKey, trustedSubnet)

	_, port, err := net.SplitHostPort(cfg.Address)
	if err != nil {
		// Фоллбэк, если адрес передан без хоста (например, ":8080") или нестандартно.
		port = strings.TrimPrefix(cfg.Address, ":")
	}
	httpSrv := newDrainableHTTP(":"+port, r)

	errCh := make(chan error, 2)
	go func() {
		if err := httpSrv.srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	var grpcSrv *grpc.Server
	if grpcLis != nil {
		grpcSrv = grpcserver.New(metricStore, auditor, trustedSubnet)
		go func() {
			if err := grpcSrv.Serve(grpcLis); err != nil {
				errCh <- err
			}
		}()
	}

	logger.Log.Info("server started",
		zap.String("address", cfg.Address),
		zap.String("grpc_address", cfg.GRPCAddress),
		zap.Bool("encryption", privateKey != nil),
		zap.String("trusted_subnet", cfg.TrustedSubnet))

	var runErr error
	select {
	case err := <-errCh:
		runErr = err
		logger.Log.Info("server stopped", zap.Error(err))
	case <-ctx.Done():
		// Получен сигнал остановки — переходим к штатному завершению.
	}

	stop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	var stopping sync.WaitGroup
	stopping.Go(func() { httpSrv.stop(shutdownCtx, handlersDrainTimeout) })
	if grpcSrv != nil {
		stopping.Go(func() { stopGRPC(shutdownCtx, grpcSrv, handlersDrainTimeout) })
	}
	stopping.Wait()

	onShutdown()
	auditor.Close()

	return runErr
}

func stopGRPC(ctx context.Context, srv *grpc.Server, drain time.Duration) {
	done := make(chan struct{})
	go func() {
		srv.GracefulStop()
		close(done)
	}()

	select {
	case <-done:
		return
	case <-ctx.Done():
		logger.Log.Info("grpc graceful stop timed out", zap.Error(ctx.Err()))
		go srv.Stop()
	}

	timer := time.NewTimer(drain)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		logger.Log.Info("grpc handlers did not finish", zap.Duration("drain", drain))
	}
}

func buildAuditor(cfg *config.ServerConfig) (*audit.Notifier, error) {
	notifier := audit.NewNotifier()

	if cfg.AuditFile != "" {
		sink, err := audit.NewFileSink(cfg.AuditFile)
		if err != nil {
			notifier.Close()
			return nil, err
		}

		notifier.Subscribe(sink)
		logger.Log.Info("audit sink: file", zap.String("file", cfg.AuditFile))
	}

	if cfg.AuditURL != "" {
		sink, err := audit.NewHTTPSink(cfg.AuditURL)
		if err != nil {
			notifier.Close()
			return nil, err
		}

		notifier.Subscribe(sink)
		logger.Log.Info("audit sink: http", zap.String("url", cfg.AuditURL))
	}

	if !notifier.Enabled() {
		logger.Log.Info("audit disabled")
	}

	return notifier, nil
}

func buildStorage(ctx context.Context, cfg *config.ServerConfig, conn *sql.DB) (storage.MetricStorage, func()) {
	noop := func() {}

	if conn != nil {
		pingCtx, cancelPing := context.WithTimeout(context.Background(), dbStartupTimeout)
		if err := conn.PingContext(pingCtx); err != nil {
			logger.Log.Info("database ping failed on startup", zap.Error(err))
		} else {
			logger.Log.Info("database connected")
		}
		cancelPing()

		if err := migrations.Up(conn); err != nil {
			logger.Log.Info("database migrations failed", zap.Error(err))
		}

		logger.Log.Info("storage: database")
		return dbstore.New(conn), noop
	}

	store := storage.NewMemStorage()

	if cfg.FileStoragePath == "" {
		logger.Log.Info("storage: memory")
		return store, noop
	}

	fs := filestore.New(cfg.FileStoragePath)

	// Восстановление ранее сохранённых значений.
	if cfg.Restore {
		metrics, err := fs.Load()
		if err != nil {
			logger.Log.Info("restore skipped", zap.Error(err))
		} else {
			store.LoadAll(metrics)
			logger.Log.Info("metrics restored",
				zap.Int("count", len(metrics)),
				zap.String("file", cfg.FileStoragePath))
		}
	}

	onShutdown := func() {
		if err := fs.SaveFrom(context.Background(), store); err != nil {
			logger.Log.Info("final dump failed", zap.Error(err))
		} else {
			logger.Log.Info("metrics saved on shutdown", zap.String("file", cfg.FileStoragePath))
		}
	}

	// Выбор режима записи на диск.
	if cfg.StoreInterval <= 0 {
		// Синхронный режим: пишем на диск при каждом обновлении.
		logger.Log.Info("disk persistence: synchronous",
			zap.String("file", cfg.FileStoragePath))
		return filestore.NewSyncStorage(store, fs), onShutdown
	}

	// Асинхронный режим: периодический сброс снимка на диск.
	go periodicSave(ctx, fs, store, cfg.StoreInterval)
	logger.Log.Info("disk persistence: periodic",
		zap.Duration("interval", cfg.StoreInterval),
		zap.String("file", cfg.FileStoragePath))

	return store, onShutdown
}

func periodicSave(ctx context.Context, fs *filestore.FileStore, src filestore.Snapshotter, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := fs.SaveFrom(ctx, src); err != nil {
				logger.Log.Info("periodic dump failed", zap.Error(err))
			}
		}
	}
}
