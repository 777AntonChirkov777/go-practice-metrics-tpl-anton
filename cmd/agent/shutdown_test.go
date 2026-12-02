package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"practice/internal/model"
	"practice/internal/shutdown"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type logWatcher struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	marker string
	seen   chan struct{}
	once   sync.Once
}

func newLogWatcher(marker string) *logWatcher {
	return &logWatcher{marker: marker, seen: make(chan struct{})}
}

func (w *logWatcher) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.buf.Write(p)
	if strings.Contains(w.buf.String(), w.marker) {
		w.once.Do(func() { close(w.seen) })
	}

	return len(p), nil
}

func (w *logWatcher) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.buf.String()
}

func TestSignalDeliversFinalReport(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("на Windows тест не может послать процессу SIGTERM, SIGINT и SIGQUIT")
	}

	bin := buildBinary(t)

	for _, sig := range shutdown.Signals() {
		t.Run(sig.String(), func(t *testing.T) {
			batches := make(chan []model.Metrics, 16)

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				zr, err := gzip.NewReader(r.Body)
				if err != nil {
					t.Errorf("тело отчёта не сжато gzip: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				defer zr.Close()

				var batch []model.Metrics
				if err := json.NewDecoder(zr).Decode(&batch); err != nil {
					t.Errorf("тело отчёта не JSON-массив метрик: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}

				batches <- batch
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()

			stdout := newLogWatcher(`"msg":"agent started"`)
			var stderr bytes.Buffer

			cmd := exec.CommandContext(ctx, bin)
			cmd.Env = append(os.Environ(),
				"ADDRESS="+srv.Listener.Addr().String(),
				"REPORT_INTERVAL=3600",
				"POLL_INTERVAL=3600",
				"RATE_LIMIT=1",
				"KEY=",
				"CRYPTO_KEY=",
				"CONFIG=",
			)
			cmd.Stdout = stdout
			cmd.Stderr = &stderr
			require.NoError(t, cmd.Start())

			select {
			case <-stdout.seen:
			case <-ctx.Done():
				t.Fatalf("агент не сообщил о запуске\nstdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
			}

			require.NoError(t, cmd.Process.Signal(sig))
			require.NoError(t, cmd.Wait(), "stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())

			assert.Equal(t, 0, cmd.ProcessState.ExitCode())
			assert.NotContains(t, stderr.String(), "goroutine ", "по сигналу не должно быть дампа горутин")

			select {
			case batch := <-batches:
				var pollCount *int64
				for _, m := range batch {
					if m.ID == "PollCount" {
						pollCount = m.Delta
					}
				}
				require.NotNil(t, pollCount, "в финальном отчёте нет PollCount")
				assert.Equal(t, int64(1), *pollCount)
			default:
				t.Fatalf("сервер не получил финальный отчёт\nstdout:\n%s", stdout.String())
			}
		})
	}
}
