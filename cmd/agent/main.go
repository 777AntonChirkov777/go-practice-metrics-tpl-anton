package main

import (
	"context"
	"crypto/rsa"
	"fmt"
	"os"
	"time"

	agent "practice/internal/agent"
	"practice/internal/buildinfo"
	config "practice/internal/config"
	"practice/internal/encryption"
	"practice/internal/logger"
	"practice/internal/shutdown"

	"go.uber.org/zap"
	"google.golang.org/grpc"
)

const shutdownTimeout = 10 * time.Second

var (
	buildVersion string
	buildDate    string
	buildCommit  string
)

func main() {
	buildinfo.Print(os.Stdout, buildVersion, buildDate, buildCommit)

	// Уровень зафиксирован: по заданию все сообщения логгера — Info.
	if err := logger.Initialize("info"); err != nil {
		fmt.Fprintf(os.Stderr, "ошибка инициализации логгера: %v\n", err)
		os.Exit(1)
	}

	acfg, err := config.GetAgentConfig(os.Args[1:])

	if err != nil {
		fmt.Fprintf(os.Stderr, "ошибка конфигурации: %v\n", err)
		os.Exit(1)
	}

	var publicKey *rsa.PublicKey
	if acfg.CryptoKey != "" {
		publicKey, err = encryption.LoadPublicKey(acfg.CryptoKey)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ошибка загрузки ключа шифрования: %v\n", err)
			os.Exit(1)
		}
	}

	transport, serverAddress := "http", acfg.Address
	var opts []agent.Option
	var grpcConn *grpc.ClientConn
	if acfg.GRPCAddress != "" {
		grpcConn, err = agent.NewGRPCConn(acfg.GRPCAddress)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ошибка gRPC-соединения: %v\n", err)
			os.Exit(1)
		}
		opts = append(opts, agent.WithGRPC(grpcConn, acfg.GRPCAddress))
		transport, serverAddress = "grpc", acfg.GRPCAddress

		if acfg.Key != "" || acfg.CryptoKey != "" {
			logger.Log.Info("key and crypto-key are not applied to gRPC")
		}
	}

	ctx, stop := shutdown.NotifyContext(context.Background())
	defer stop()

	agent := agent.NewAgent(
		acfg.PollInterval,
		acfg.ReportInterval,
		"http://"+acfg.Address,
		acfg.Key,
		acfg.RateLimit,
		publicKey,
		opts...,
	)

	agent.Start(ctx)

	logger.Log.Info("agent started",
		zap.String("transport", transport),
		zap.String("server_address", serverAddress),
		zap.Duration("report_interval", acfg.ReportInterval),
		zap.Duration("poll_interval", acfg.PollInterval),
		zap.Bool("signing", acfg.Key != "" && grpcConn == nil),
		zap.Bool("encryption", publicKey != nil && grpcConn == nil),
		zap.Int("rate_limit", acfg.RateLimit),
	)

	// Ожидаем сигнала завершения.
	<-ctx.Done()
	stop()
	logger.Log.Info("agent shutting down", zap.Duration("timeout", shutdownTimeout))

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := agent.Shutdown(shutdownCtx); err != nil {
		logger.Log.Info("agent shutdown incomplete", zap.Error(err))
	}

	if grpcConn != nil {
		if err := grpcConn.Close(); err != nil {
			logger.Log.Info("grpc connection close failed", zap.Error(err))
		}
	}

	logger.Log.Info("agent stopped")
	logger.Sync()
}
