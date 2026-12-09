package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	"practice/internal/subnet"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveRealIPUsesRouteToServer(t *testing.T) {
	assert.Equal(t, "127.0.0.1", resolveRealIP("http://127.0.0.1:1"))
	assert.Equal(t, "127.0.0.1", resolveRealIP("http://127.0.0.1"))
}

func TestRouteIPRejectsBrokenURL(t *testing.T) {
	_, err := routeIP("http://[::1")
	assert.Error(t, err)
}

func TestResolveRealIPFallsBackToInterface(t *testing.T) {
	got := resolveRealIP("http://[::1")

	want, err := interfaceIP()
	if err != nil {
		assert.Empty(t, got)
		return
	}
	assert.Equal(t, want, got)

	addr, parseErr := netip.ParseAddr(got)
	require.NoError(t, parseErr)
	assert.True(t, addr.Is4())
	assert.False(t, addr.IsLoopback())
}

func TestAgentSendsRealIPHeader(t *testing.T) {
	var (
		mu  sync.Mutex
		got []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Header.Get(subnet.Header))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	agent := NewAgent(time.Second, time.Second, srv.URL, "", 1, nil)
	agent.CollectMetrics()
	require.NoError(t, agent.sendBatch(context.Background(), agent.snapshot()))

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, got, 1)
	assert.Equal(t, "127.0.0.1", got[0])
}

func TestSendBatchRetryKeepsRealIP(t *testing.T) {
	tr := &stubTransport{statuses: []int{
		http.StatusInternalServerError,
		http.StatusOK,
	}}

	agent := NewAgent(time.Second, time.Second, "http://127.0.0.1:1", "", 1, nil)
	agent.client = &http.Client{Transport: tr}
	agent.retryDelays = []time.Duration{0, 0, 0}

	agent.CollectMetrics()
	agent.sendBatch(context.Background(), agent.snapshot())

	tr.mu.Lock()
	defer tr.mu.Unlock()

	require.Equal(t, 2, tr.calls)
	assert.Equal(t, "127.0.0.1", tr.headers[0].Get(subnet.Header))
	assert.Equal(t, tr.headers[0].Get(subnet.Header), tr.headers[1].Get(subnet.Header))
}

func TestSendBatchWithoutRealIPOmitsHeader(t *testing.T) {
	tr := &stubTransport{}

	agent := NewAgent(time.Second, time.Second, "http://127.0.0.1:1", "", 1, nil)
	agent.client = &http.Client{Transport: tr}
	agent.realIP = ""

	agent.CollectMetrics()
	agent.sendBatch(context.Background(), agent.snapshot())

	tr.mu.Lock()
	defer tr.mu.Unlock()

	require.Equal(t, 1, tr.calls)
	assert.Empty(t, tr.headers[0].Values(subnet.Header))
}

func TestSendBatchForbiddenIsNotRetried(t *testing.T) {
	tr := &stubTransport{statuses: []int{
		http.StatusForbidden,
		http.StatusOK,
	}}

	agent := NewAgent(time.Second, time.Second, "http://127.0.0.1:1", "", 1, nil)
	agent.client = &http.Client{Transport: tr}
	agent.retryDelays = []time.Duration{0, 0, 0}

	agent.CollectMetrics()
	err := agent.sendBatch(context.Background(), agent.snapshot())

	tr.mu.Lock()
	defer tr.mu.Unlock()

	assert.Error(t, err)
	assert.Equal(t, 1, tr.calls)
}
