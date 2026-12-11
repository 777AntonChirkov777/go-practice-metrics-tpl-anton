package main

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"practice/internal/model"
	"practice/internal/server"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/test/bufconn"
)

type postResult struct {
	status int
	err    error
}

func startStoppableHTTP(t *testing.T, store *blockingStore) (*drainableHTTP, *http.Client) {
	t.Helper()

	lis := bufconn.Listen(1 << 20)
	d := newDrainableHTTP("", server.NewRouter(store, silentAuditor{}, nil, "", nil, netip.Prefix{}))
	go func() { _ = d.srv.Serve(lis) }()

	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return lis.DialContext(ctx) },
	}}
	t.Cleanup(client.CloseIdleConnections)

	return d, client
}

func postInBackground(client *http.Client) <-chan postResult {
	result := make(chan postResult, 1)
	go func() {
		resp, err := client.Post("http://bufnet/updates/", "application/json",
			strings.NewReader(`[{"id":"InFlight","type":"gauge","value":1}]`))
		if err != nil {
			result <- postResult{err: err}
			return
		}
		_ = resp.Body.Close()
		result <- postResult{status: resp.StatusCode}
	}()
	return result
}

func TestStopHTTPWaitsForInFlightRequest(t *testing.T) {
	store := newBlockingStore(false)
	defer store.unblock()
	d, client := startStoppableHTTP(t, store)

	result := postInBackground(client)
	<-store.entered

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stopped := make(chan struct{})
	go func() {
		d.stop(ctx, time.Second)
		close(stopped)
	}()

	select {
	case <-stopped:
		t.Fatal("stop вернулся, не дождавшись запроса в обработке")
	case <-time.After(100 * time.Millisecond):
	}

	store.unblock()

	r := <-result
	require.NoError(t, r.err)
	require.Equal(t, http.StatusOK, r.status)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("stop не вернулся после завершения запроса")
	}

	m, err := store.Get(context.Background(), model.Gauge, "InFlight")
	require.NoError(t, err)
	require.Equal(t, 1.0, m.Value)
}

func TestStopHTTPWaitsForCancelledHandler(t *testing.T) {
	store := newBlockingStore(false)
	defer store.unblock()
	d, client := startStoppableHTTP(t, store)

	result := postInBackground(client)
	<-store.entered

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	d.stop(ctx, time.Second)

	select {
	case <-store.exited:
	default:
		t.Fatal("stop вернулся, пока прерванный хендлер ещё обращается к хранилищу")
	}
	require.Error(t, (<-result).err)
}

func TestStopHTTPDoesNotOutliveDeadline(t *testing.T) {
	store := newBlockingStore(true)
	defer store.unblock()
	d, client := startStoppableHTTP(t, store)

	result := postInBackground(client)
	<-store.entered

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	stopped := make(chan struct{})
	go func() {
		d.stop(ctx, 100*time.Millisecond)
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("stop держит остановку дольше срока из-за хендлера, игнорирующего отмену")
	}

	require.Error(t, (<-result).err)
}
