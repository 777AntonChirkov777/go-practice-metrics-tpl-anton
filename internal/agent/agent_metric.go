package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"practice/internal/encryption"
	"practice/internal/hash"
	"practice/internal/logger"
	"practice/internal/model"
	pb "practice/internal/proto"
	"practice/internal/retry"
	"practice/internal/subnet"

	"go.uber.org/zap"
)

// Agent отвечает за сбор метрик и их отправку на сервер.
type Agent struct {
	pollInterval   time.Duration
	reportInterval time.Duration
	serverURL      string
	realIP         string
	key            string
	publicKey      *rsa.PublicKey
	client         *http.Client
	retryDelays    []time.Duration
	rateLimit      int
	jobs           chan []model.Metrics
	mu             sync.Mutex
	gauges         map[string]float64
	pollCount      int64
	randomValue    float64
	dirty          bool
	wg             sync.WaitGroup
	collectors     sync.WaitGroup
	runCtx         context.Context
	stopRun        context.CancelFunc
	sendCtx        context.Context
	sendCancel     context.CancelFunc
	undelivered    atomic.Int64
	send           func(context.Context, []model.Metrics) error
	grpcClient     pb.MetricsClient
	grpcAddress    string
	grpcTimeout    time.Duration
}

// ErrReportsDropped сообщает, что при остановке агента часть снимков метрик
// не была доставлена на сервер.
var ErrReportsDropped = errors.New("undelivered reports dropped on shutdown")

// NewAgent создает новый экземпляр агента.
func NewAgent(pollInterval, reportInterval time.Duration, serverURL, key string, rateLimit int, publicKey *rsa.PublicKey, opts ...Option) *Agent {
	runCtx, stopRun := context.WithCancel(context.Background())
	sendCtx, sendCancel := context.WithCancel(context.Background())

	a := &Agent{
		runCtx:         runCtx,
		stopRun:        stopRun,
		sendCtx:        sendCtx,
		sendCancel:     sendCancel,
		pollInterval:   pollInterval,
		reportInterval: reportInterval,
		serverURL:      serverURL,
		key:            key,
		publicKey:      publicKey,
		client:         &http.Client{Timeout: 5 * time.Second},
		retryDelays:    retry.DefaultDelays,
		rateLimit:      rateLimit,
		jobs:           make(chan []model.Metrics, rateLimit),
		gauges:         make(map[string]float64),
		grpcTimeout:    defaultGRPCTimeout,
	}
	a.send = a.sendBatch

	for _, opt := range opts {
		opt(a)
	}

	if a.grpcClient == nil {
		a.realIP = resolveRealIP(serverURL)
	}

	return a
}

// CollectMetrics обновляет все метрики (gauge и counter) из пакета runtime,
// а также пользовательские PollCount и RandomValue.
func (a *Agent) CollectMetrics() {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	a.mu.Lock()
	defer a.mu.Unlock()

	// Метрики типа gauge из runtime.
	a.gauges["Alloc"] = float64(m.Alloc)
	a.gauges["BuckHashSys"] = float64(m.BuckHashSys)
	a.gauges["Frees"] = float64(m.Frees)
	a.gauges["GCCPUFraction"] = m.GCCPUFraction
	a.gauges["GCSys"] = float64(m.GCSys)
	a.gauges["HeapAlloc"] = float64(m.HeapAlloc)
	a.gauges["HeapIdle"] = float64(m.HeapIdle)
	a.gauges["HeapInuse"] = float64(m.HeapInuse)
	a.gauges["HeapObjects"] = float64(m.HeapObjects)
	a.gauges["HeapReleased"] = float64(m.HeapReleased)
	a.gauges["HeapSys"] = float64(m.HeapSys)
	a.gauges["LastGC"] = float64(m.LastGC)
	a.gauges["Lookups"] = float64(m.Lookups)
	a.gauges["MCacheInuse"] = float64(m.MCacheInuse)
	a.gauges["MCacheSys"] = float64(m.MCacheSys)
	a.gauges["MSpanInuse"] = float64(m.MSpanInuse)
	a.gauges["MSpanSys"] = float64(m.MSpanSys)
	a.gauges["Mallocs"] = float64(m.Mallocs)
	a.gauges["NextGC"] = float64(m.NextGC)
	a.gauges["NumForcedGC"] = float64(m.NumForcedGC)
	a.gauges["NumGC"] = float64(m.NumGC)
	a.gauges["OtherSys"] = float64(m.OtherSys)
	a.gauges["PauseTotalNs"] = float64(m.PauseTotalNs)
	a.gauges["StackInuse"] = float64(m.StackInuse)
	a.gauges["StackSys"] = float64(m.StackSys)
	a.gauges["Sys"] = float64(m.Sys)
	a.gauges["TotalAlloc"] = float64(m.TotalAlloc)

	// Пользовательские метрики.
	a.pollCount++
	a.randomValue = rand.Float64()
	a.gauges["RandomValue"] = a.randomValue
	a.dirty = true
}

// snapshot копирует данные, чтобы не держать лок при HTTP-запросах.
func (a *Agent) snapshot() []model.Metrics {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.snapshotLocked()
}

func (a *Agent) finalSnapshot() []model.Metrics {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.dirty {
		return nil
	}

	return a.snapshotLocked()
}

func (a *Agent) snapshotLocked() []model.Metrics {
	a.dirty = false

	if len(a.gauges) == 0 && a.pollCount == 0 {
		return nil
	}

	batch := make([]model.Metrics, 0, len(a.gauges)+1)
	for name, val := range a.gauges {
		batch = append(batch, model.NewGaugeDTO(name, val))
	}
	batch = append(batch, model.NewCounterDTO("PollCount", a.pollCount))

	return batch
}

// gzipJSON сжимает тело в gzip. Сжимаем в буфер целиком (тело одной метрики
// крохотное), а не потоком: так проще выставить корректный Content-Length
// и переиспользовать *bytes.Reader при возможных ретраях.
func gzipJSON(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		zw.Close()
		return nil, err
	}
	// Close обязателен ДО чтения buf: он дописывает контрольную сумму и хвост,
	// без него gzip.NewReader на сервере вернёт unexpected EOF.
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (a *Agent) sendBatch(ctx context.Context, batch []model.Metrics) error {
	// Слэш на конце — форма, которую использует сервер и автотесты; сервер
	// принимает обе.
	url := a.serverURL + "/updates/"

	body, err := json.Marshal(batch)
	if err != nil {
		logger.Log.Info("marshal batch failed",
			zap.Int("metrics", len(batch)), zap.Error(err))
		return err
	}

	sign := a.sign(body)

	body, err = gzipJSON(body)
	if err != nil {
		logger.Log.Info("gzip batch failed",
			zap.Int("metrics", len(batch)), zap.Error(err))
		return err
	}

	if a.publicKey != nil {
		body, err = encryption.Encrypt(a.publicKey, body)
		if err != nil {
			logger.Log.Info("encrypt batch failed",
				zap.Int("metrics", len(batch)), zap.Error(err))
			return err
		}
	}

	err = retry.Do(ctx, "agent.sendBatch", a.retryDelays, isRetriable,
		func(ctx context.Context) error {
			return a.postBatch(ctx, url, body, sign)
		})
	if err != nil {
		logger.Log.Info("send batch failed",
			zap.String("url", url), zap.Error(err))
	}

	return err
}

func (a *Agent) postBatch(ctx context.Context, url string, body []byte, sign string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	// Content-Type описывает распакованное тело, Content-Encoding — как оно
	// упаковано на проводе. Оба заголовка обязательны.
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	if a.publicKey != nil {
		req.Header.Set(encryption.Header, encryption.Scheme)
	}
	if sign != "" {
		req.Header.Set(hash.Header, sign)
	}
	if a.realIP != "" {
		req.Header.Set(subnet.Header, a.realIP)
	}

	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return &statusError{code: resp.StatusCode}
	}

	return nil
}

func (a *Agent) sign(body []byte) string {
	if a.key == "" {
		return ""
	}

	return hash.Sum(a.key, body)
}

// Start запускает периодический сбор и отправку метрик.
// Работает до тех пор, пока ctx не будет отменён или не будет вызван Shutdown.
func (a *Agent) Start(ctx context.Context) {
	context.AfterFunc(ctx, a.stopRun)

	// Немедленный первый сбор метрик.
	a.CollectMetrics()

	a.collectors.Add(1)
	go a.runRuntimeCollector(a.runCtx)

	a.collectors.Add(1)
	go a.runSystemCollector(a.runCtx)

	a.wg.Add(1)
	go a.runDispatcher(a.runCtx)

	for i := 0; i < a.rateLimit; i++ {
		a.wg.Add(1)
		go a.runWorker(a.sendCtx)
	}
}

func (a *Agent) runRuntimeCollector(ctx context.Context) {
	defer a.collectors.Done()

	ticker := time.NewTicker(a.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			if ctx.Err() == nil {
				a.CollectMetrics()
			}
		case <-ctx.Done():
			return
		}
	}
}

// GetMetrics возвращает копии текущих значений метрик (для тестирования).
func (a *Agent) GetMetrics() (gauges map[string]float64, pollCount int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	gauges = make(map[string]float64, len(a.gauges))
	for k, v := range a.gauges {
		gauges[k] = v
	}
	pollCount = a.pollCount
	return
}

// Shutdown останавливает агента: прекращает сбор метрик и плановые отчёты,
// даже если контекст, переданный в Start, не отменён, и ждёт доставки снимков,
// которые уже в обработке. Когда ctx истекает, Shutdown прерывает отправку и
// сразу возвращает управление, не дожидаясь внутренних горутин. Если при
// остановке хотя бы один снимок не доставлен, возвращаемая ошибка содержит
// ErrReportsDropped, а при истёкшем ctx — ещё и ctx.Err().
func (a *Agent) Shutdown(ctx context.Context) error {
	a.stopRun()

	done := make(chan struct{})
	go func() {
		a.wg.Wait()
		close(done)
	}()

	var err error
	select {
	case <-done:
	case <-ctx.Done():
		err = ctx.Err()
	}
	a.sendCancel()

	if dropped := a.undelivered.Load(); dropped > 0 {
		logger.Log.Info("undelivered reports dropped on shutdown",
			zap.Int64("dropped", dropped))
		err = errors.Join(err, fmt.Errorf("%w: %d", ErrReportsDropped, dropped))
	}

	return err
}
