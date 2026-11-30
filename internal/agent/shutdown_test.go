package agent

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"practice/internal/logger"
	"practice/internal/model"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func decodeBatch(t *testing.T, r *http.Request) []model.Metrics {
	t.Helper()

	zr, err := gzip.NewReader(r.Body)
	if err != nil {
		t.Errorf("тело запроса не сжато gzip: %v", err)
		return nil
	}
	defer zr.Close()

	var batch []model.Metrics
	if err := json.NewDecoder(zr).Decode(&batch); err != nil {
		t.Errorf("тело запроса не JSON-массив метрик: %v", err)
		return nil
	}

	return batch
}

func pollCountOf(batch []model.Metrics) (int64, bool) {
	for _, m := range batch {
		if m.ID == "PollCount" && m.Delta != nil {
			return *m.Delta, true
		}
	}

	return 0, false
}

func runWithoutCollectors(ctx context.Context, a *Agent) {
	a.wg.Add(1)
	go a.runDispatcher(ctx)

	for range a.rateLimit {
		a.wg.Add(1)
		go a.runWorker(a.sendCtx)
	}
}

func isDirty(a *Agent) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.dirty
}

func shutdownWithin(a *Agent, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	return a.Shutdown(ctx)
}

func waitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()

	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal(what)
	}
}

type gate struct {
	release chan struct{}
	once    sync.Once
}

func newGate(t *testing.T) *gate {
	g := &gate{release: make(chan struct{})}
	t.Cleanup(g.open)
	return g
}

func (g *gate) open() {
	g.once.Do(func() { close(g.release) })
}

func TestShutdownLetsInFlightRequestFinish(t *testing.T) {
	arrived := make(chan struct{}, 4)
	g := newGate(t)
	var completed, aborted atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		batch := decodeBatch(t, r)
		arrived <- struct{}{}
		<-g.release
		if r.Context().Err() != nil {
			aborted.Add(1)
			return
		}
		if len(batch) > 0 {
			completed.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	a := NewAgent(time.Hour, time.Hour, srv.URL, "", 1, nil)
	a.CollectMetrics()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runWithoutCollectors(ctx, a)

	a.jobs <- a.snapshot()
	waitSignal(t, arrived, "воркер не начал отправку")

	cancel()

	result := make(chan error, 1)
	go func() { result <- shutdownWithin(a, 5*time.Second) }()

	select {
	case err := <-result:
		t.Fatalf("Shutdown вернулся раньше ответа сервера: %v", err)
	case <-time.After(200 * time.Millisecond):
	}

	g.open()

	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("Shutdown() = %v, want nil: дренаж обязан закончиться до дедлайна", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Shutdown не вернулся после ответа сервера")
	}

	if got := aborted.Load(); got != 0 {
		t.Errorf("прервано запросов = %d, want 0: сигнал не должен обрывать запрос в полёте", got)
	}
	if got := completed.Load(); got != 1 {
		t.Errorf("доставлено батчей = %d, want 1", got)
	}
}

func TestShutdownDeliversQueuedReports(t *testing.T) {
	arrived := make(chan struct{}, 4)
	g := newGate(t)
	var delivered atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(decodeBatch(t, r)) > 0 {
			delivered.Add(1)
		}
		arrived <- struct{}{}
		<-g.release
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	a := NewAgent(time.Hour, time.Hour, srv.URL, "", 1, nil)
	a.CollectMetrics()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runWithoutCollectors(ctx, a)

	a.jobs <- a.snapshot()
	waitSignal(t, arrived, "воркер не начал отправку")
	a.jobs <- a.snapshot()

	cancel()

	result := make(chan error, 1)
	go func() { result <- shutdownWithin(a, 5*time.Second) }()

	g.open()

	if err := <-result; err != nil {
		t.Fatalf("Shutdown() = %v, want nil", err)
	}
	if got := delivered.Load(); got != 2 {
		t.Errorf("доставлено батчей = %d, want 2: снимок из очереди обязан уйти при остановке", got)
	}
}

func TestShutdownKeepsSnapshotWaitingForWorker(t *testing.T) {
	arrived := make(chan struct{}, 4)
	g := newGate(t)
	var delivered atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(decodeBatch(t, r)) > 0 {
			delivered.Add(1)
		}
		arrived <- struct{}{}
		<-g.release
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	a := NewAgent(time.Hour, 10*time.Millisecond, srv.URL, "", 1, nil)
	a.CollectMetrics()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a.wg.Add(1)
	go a.runWorker(a.sendCtx)

	a.jobs <- a.snapshot()
	waitSignal(t, arrived, "воркер не начал отправку")
	a.jobs <- a.snapshot()
	a.CollectMetrics()

	a.wg.Add(1)
	go a.runDispatcher(ctx)

	deadline := time.Now().Add(5 * time.Second)
	for isDirty(a) {
		if time.Now().After(deadline) {
			t.Fatal("диспетчер не снял плановый снимок")
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancel()

	result := make(chan error, 1)
	go func() { result <- shutdownWithin(a, 5*time.Second) }()

	g.open()

	if err := <-result; err != nil {
		t.Fatalf("Shutdown() = %v, want nil", err)
	}
	if got := delivered.Load(); got != 3 {
		t.Errorf("доставлено батчей = %d, want 3: снимок, ожидавший воркера, не должен теряться при остановке", got)
	}
}

func TestShutdownSendsFinalSnapshotOnlyWithNewData(t *testing.T) {
	tests := []struct {
		name          string
		pollAfterLast bool
		wantRequests  int64
	}{
		{name: "после последнего снимка был опрос", pollAfterLast: true, wantRequests: 1},
		{name: "новых данных нет", pollAfterLast: false, wantRequests: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var requests, lastPollCount atomic.Int64

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if pc, ok := pollCountOf(decodeBatch(t, r)); ok {
					lastPollCount.Store(pc)
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			a := NewAgent(time.Hour, time.Hour, srv.URL, "", 1, nil)
			a.CollectMetrics()
			a.snapshot()
			if tc.pollAfterLast {
				a.CollectMetrics()
			}

			ctx, cancel := context.WithCancel(context.Background())
			runWithoutCollectors(ctx, a)
			cancel()

			if err := shutdownWithin(a, 5*time.Second); err != nil {
				t.Fatalf("Shutdown() = %v, want nil", err)
			}

			if got := requests.Load(); got != tc.wantRequests {
				t.Fatalf("запросов = %d, want %d", got, tc.wantRequests)
			}
			if tc.wantRequests > 0 {
				if got := lastPollCount.Load(); got != 2 {
					t.Errorf("PollCount в финальном снимке = %d, want 2", got)
				}
			}
		})
	}
}

func TestShutdownBeforeFirstReportDeliversStartupValues(t *testing.T) {
	var requests, lastPollCount atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if pc, ok := pollCountOf(decodeBatch(t, r)); ok {
			lastPollCount.Store(pc)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	a := NewAgent(time.Hour, time.Hour, srv.URL, "", 1, nil)

	ctx, cancel := context.WithCancel(context.Background())
	a.Start(ctx)
	cancel()

	if err := shutdownWithin(a, 5*time.Second); err != nil {
		t.Fatalf("Shutdown() = %v, want nil", err)
	}

	if got := requests.Load(); got != 1 {
		t.Fatalf("запросов = %d, want 1: значения первого опроса уходят финальным снимком", got)
	}
	if got := lastPollCount.Load(); got != 1 {
		t.Errorf("PollCount = %d, want 1", got)
	}
}

func TestShutdownRetriesDuringDrain(t *testing.T) {
	firstAttempt := make(chan struct{}, 1)
	var attempts, delivered atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		batch := decodeBatch(t, r)
		if attempts.Add(1) == 1 {
			firstAttempt <- struct{}{}
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if len(batch) > 0 {
			delivered.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	a := NewAgent(time.Hour, time.Hour, srv.URL, "", 1, nil)
	a.retryDelays = []time.Duration{200 * time.Millisecond, 200 * time.Millisecond, 200 * time.Millisecond}
	a.CollectMetrics()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runWithoutCollectors(ctx, a)

	a.jobs <- a.snapshot()
	waitSignal(t, firstAttempt, "первая попытка не дошла до сервера")

	cancel()

	if err := shutdownWithin(a, 5*time.Second); err != nil {
		t.Fatalf("Shutdown() = %v, want nil", err)
	}

	if got := attempts.Load(); got != 2 {
		t.Errorf("попыток = %d, want 2: повтор после сигнала обязан выполниться", got)
	}
	if got := delivered.Load(); got != 1 {
		t.Errorf("доставлено батчей = %d, want 1", got)
	}
}

func TestShutdownDropsUndeliveredOnDeadline(t *testing.T) {
	core, logs := observer.New(zapcore.InfoLevel)
	prev := logger.Log
	logger.Log = zap.New(core)
	t.Cleanup(func() { logger.Log = prev })

	arrived := make(chan struct{}, 4)
	g := newGate(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decodeBatch(t, r)
		arrived <- struct{}{}
		select {
		case <-g.release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()

	a := NewAgent(time.Hour, time.Hour, srv.URL, "", 1, nil)
	a.CollectMetrics()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runWithoutCollectors(ctx, a)

	a.jobs <- a.snapshot()
	waitSignal(t, arrived, "воркер не начал отправку")
	a.CollectMetrics()

	cancel()

	const drainDeadline = 300 * time.Millisecond
	started := time.Now()
	err := shutdownWithin(a, drainDeadline)
	elapsed := time.Since(started)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown() = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > drainDeadline+2*time.Second {
		t.Errorf("Shutdown занял %v: зависший запрос обязан прерываться по дедлайну", elapsed)
	}

	entries := logs.FilterMessage("undelivered reports dropped on shutdown").All()
	if len(entries) != 1 {
		t.Fatalf("записей об отброшенных снимках = %d, want 1", len(entries))
	}
	if got := entries[0].ContextMap()["dropped"]; got != int64(2) {
		t.Errorf("dropped = %v, want 2: прерванный запрос и финальный снимок", got)
	}
}
