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

func runWithoutCollectors(a *Agent) {
	a.wg.Add(1)
	go a.runDispatcher(a.runCtx)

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

func waitUntil(t *testing.T, cond func() bool, what string) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func captureLogs(t *testing.T) *observer.ObservedLogs {
	t.Helper()

	core, logs := observer.New(zapcore.InfoLevel)
	prev := logger.Log
	logger.Log = zap.New(core)
	t.Cleanup(func() { logger.Log = prev })

	return logs
}

func droppedLogged(t *testing.T, logs *observer.ObservedLogs, want int64) {
	t.Helper()

	entries := logs.FilterMessage("undelivered reports dropped on shutdown").All()
	if len(entries) != 1 {
		t.Fatalf("записей об отброшенных снимках = %d, want 1", len(entries))
	}
	if got := entries[0].ContextMap()["dropped"]; got != want {
		t.Errorf("dropped = %v, want %d", got, want)
	}
}

type gate struct {
	release chan struct{}
	once    sync.Once
}

func newGate() *gate {
	return &gate{release: make(chan struct{})}
}

func (g *gate) open() {
	g.once.Do(func() { close(g.release) })
}

func newGatedServer(t *testing.T, g *gate, h http.HandlerFunc) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		g.open()
		srv.Close()
	})

	return srv
}

func TestShutdownLetsInFlightRequestFinish(t *testing.T) {
	arrived := make(chan struct{}, 4)
	g := newGate()
	var completed, aborted atomic.Int64

	srv := newGatedServer(t, g, func(w http.ResponseWriter, r *http.Request) {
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
	})

	a := NewAgent(time.Hour, time.Hour, srv.URL, "", 1, nil)
	a.CollectMetrics()
	runWithoutCollectors(a)

	a.enqueue(a.snapshot())
	waitSignal(t, arrived, "воркер не начал отправку")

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
	g := newGate()
	var delivered atomic.Int64

	srv := newGatedServer(t, g, func(w http.ResponseWriter, r *http.Request) {
		if len(decodeBatch(t, r)) > 0 {
			delivered.Add(1)
		}
		arrived <- struct{}{}
		<-g.release
		w.WriteHeader(http.StatusOK)
	})

	a := NewAgent(time.Hour, time.Hour, srv.URL, "", 1, nil)
	a.CollectMetrics()
	runWithoutCollectors(a)

	a.enqueue(a.snapshot())
	waitSignal(t, arrived, "воркер не начал отправку")
	a.enqueue(a.snapshot())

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
	g := newGate()
	var delivered atomic.Int64

	srv := newGatedServer(t, g, func(w http.ResponseWriter, r *http.Request) {
		if len(decodeBatch(t, r)) > 0 {
			delivered.Add(1)
		}
		arrived <- struct{}{}
		<-g.release
		w.WriteHeader(http.StatusOK)
	})

	a := NewAgent(time.Hour, 10*time.Millisecond, srv.URL, "", 1, nil)
	a.CollectMetrics()

	a.wg.Add(1)
	go a.runWorker(a.sendCtx)

	a.enqueue(a.snapshot())
	waitSignal(t, arrived, "воркер не начал отправку")
	a.enqueue(a.snapshot())
	a.CollectMetrics()

	a.wg.Add(1)
	go a.runDispatcher(a.runCtx)

	waitUntil(t, func() bool { return !isDirty(a) }, "диспетчер не снял плановый снимок")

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

			runWithoutCollectors(a)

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
	runWithoutCollectors(a)

	a.enqueue(a.snapshot())
	waitSignal(t, firstAttempt, "первая попытка не дошла до сервера")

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

func TestShutdownReportsQueuedBatchRejectedOnAllRetries(t *testing.T) {
	logs := captureLogs(t)

	arrived := make(chan struct{}, 1)
	g := newGate()
	var requests atomic.Int64

	srv := newGatedServer(t, g, func(w http.ResponseWriter, r *http.Request) {
		decodeBatch(t, r)
		if requests.Add(1) == 1 {
			arrived <- struct{}{}
			<-g.release
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	})

	a := NewAgent(time.Hour, time.Hour, srv.URL, "", 1, nil)
	a.retryDelays = []time.Duration{10 * time.Millisecond, 10 * time.Millisecond, 10 * time.Millisecond}
	a.CollectMetrics()
	runWithoutCollectors(a)

	a.enqueue(a.snapshot())
	waitSignal(t, arrived, "воркер не начал отправку")
	a.enqueue(a.snapshot())

	result := make(chan error, 1)
	go func() { result <- shutdownWithin(a, 5*time.Second) }()

	waitSignal(t, a.runCtx.Done(), "Shutdown не остановил сбор")
	g.open()

	err := <-result
	if !errors.Is(err, ErrReportsDropped) {
		t.Fatalf("Shutdown() = %v, want ErrReportsDropped: снимок, отклонённый на всех повторах, потерян", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Shutdown() = %v: повторы закончились до дедлайна, истечения дедлайна не было", err)
	}

	if got, want := requests.Load(), int64(2+len(a.retryDelays)); got != want {
		t.Errorf("запросов = %d, want %d: доставленный батч и все попытки отклонённого", got, want)
	}
	droppedLogged(t, logs, 1)
}

func TestShutdownIgnoresFailureBeforeStop(t *testing.T) {
	var requests atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decodeBatch(t, r)
		requests.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	a := NewAgent(time.Hour, time.Hour, srv.URL, "", 1, nil)
	a.CollectMetrics()
	runWithoutCollectors(a)

	a.enqueue(a.snapshot())
	waitUntil(t, func() bool { return a.undelivered.Load() == 0 }, "воркер не завершил отправку")

	if err := shutdownWithin(a, 5*time.Second); err != nil {
		t.Fatalf("Shutdown() = %v, want nil: отказ до остановки не входит в потери при остановке", err)
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("запросов = %d, want 1", got)
	}
}

func TestShutdownReturnsOnDeadlineWithStuckGoroutine(t *testing.T) {
	a := NewAgent(time.Hour, time.Hour, "http://metrics.invalid", "", 1, nil)

	a.wg.Add(1)
	t.Cleanup(a.wg.Done)

	const drainDeadline = 200 * time.Millisecond
	started := time.Now()
	err := shutdownWithin(a, drainDeadline)
	elapsed := time.Since(started)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown() = %v, want context.DeadlineExceeded", err)
	}
	if errors.Is(err, ErrReportsDropped) {
		t.Errorf("Shutdown() = %v: недоставленных снимков не было", err)
	}
	if elapsed > drainDeadline+2*time.Second {
		t.Errorf("Shutdown занял %v: зависшая горутина не должна задерживать возврат по дедлайну", elapsed)
	}
}

func TestShutdownDropsUndeliveredOnDeadline(t *testing.T) {
	logs := captureLogs(t)

	arrived := make(chan struct{}, 4)
	g := newGate()

	srv := newGatedServer(t, g, func(w http.ResponseWriter, r *http.Request) {
		decodeBatch(t, r)
		arrived <- struct{}{}
		select {
		case <-g.release:
		case <-r.Context().Done():
		}
	})

	a := NewAgent(time.Hour, time.Hour, srv.URL, "", 1, nil)
	a.CollectMetrics()
	runWithoutCollectors(a)

	a.enqueue(a.snapshot())
	waitSignal(t, arrived, "воркер не начал отправку")
	a.CollectMetrics()

	const drainDeadline = 300 * time.Millisecond
	started := time.Now()
	err := shutdownWithin(a, drainDeadline)
	elapsed := time.Since(started)
	a.wg.Wait()

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown() = %v, want context.DeadlineExceeded", err)
	}
	if !errors.Is(err, ErrReportsDropped) {
		t.Errorf("Shutdown() = %v, want ErrReportsDropped", err)
	}
	if elapsed > drainDeadline+2*time.Second {
		t.Errorf("Shutdown занял %v: зависший запрос обязан прерываться по дедлайну", elapsed)
	}

	droppedLogged(t, logs, 2)
}
