package main

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"practice/internal/grpcserver"
	"practice/internal/model"
	pb "practice/internal/proto"
	"practice/internal/storage"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

type silentAuditor struct{}

func (silentAuditor) Enabled() bool { return false }

func (silentAuditor) Record([]string, string) {}

type blockingStore struct {
	storage.MetricStorage
	ignoreCancel bool
	entered      chan struct{}
	exited       chan struct{}
	release      chan struct{}
	releaseOnce  sync.Once
}

func newBlockingStore(ignoreCancel bool) *blockingStore {
	return &blockingStore{
		MetricStorage: storage.NewMemStorage(),
		ignoreCancel:  ignoreCancel,
		entered:       make(chan struct{}),
		exited:        make(chan struct{}),
		release:       make(chan struct{}),
	}
}

func (s *blockingStore) SaveBatch(ctx context.Context, metrics []*model.Metric) error {
	close(s.entered)
	defer close(s.exited)
	if s.ignoreCancel {
		<-s.release
	} else {
		select {
		case <-s.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return s.MetricStorage.SaveBatch(ctx, metrics)
}

func (s *blockingStore) unblock() { s.releaseOnce.Do(func() { close(s.release) }) }

func startStoppableServer(t *testing.T, store storage.MetricStorage) (*grpc.Server, pb.MetricsClient) {
	t.Helper()

	lis := bufconn.Listen(1 << 20)
	srv := grpcserver.New(store, silentAuditor{}, netip.Prefix{})
	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return srv, pb.NewMetricsClient(conn)
}

func callInBackground(client pb.MetricsClient) <-chan error {
	result := make(chan error, 1)
	go func() {
		_, err := client.UpdateMetrics(context.Background(), &pb.UpdateMetricsRequest{Metrics: []*pb.Metric{
			{Id: "InFlight", Type: pb.Metric_GAUGE, Value: 1},
		}})
		result <- err
	}()
	return result
}

func TestStopGRPCWaitsForInFlightCall(t *testing.T) {
	store := newBlockingStore(false)
	defer store.unblock()
	srv, client := startStoppableServer(t, store)

	result := callInBackground(client)
	<-store.entered

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stopped := make(chan struct{})
	go func() {
		stopGRPC(ctx, srv, time.Second)
		close(stopped)
	}()

	select {
	case <-stopped:
		t.Fatal("stopGRPC вернулся, не дождавшись вызова в обработке")
	case <-time.After(100 * time.Millisecond):
	}

	store.unblock()

	require.NoError(t, <-result)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("stopGRPC не вернулся после завершения вызова")
	}

	m, err := store.Get(context.Background(), model.Gauge, "InFlight")
	require.NoError(t, err)
	require.Equal(t, 1.0, m.Value)
}

func TestStopGRPCDoesNotOutliveDeadline(t *testing.T) {
	store := newBlockingStore(true)
	defer store.unblock()
	srv, client := startStoppableServer(t, store)

	result := callInBackground(client)
	<-store.entered

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	stopped := make(chan struct{})
	go func() {
		stopGRPC(ctx, srv, 100*time.Millisecond)
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("stopGRPC держит остановку дольше срока из-за обработчика, игнорирующего отмену")
	}

	require.Error(t, <-result)
}

func TestStopGRPCWaitsForCancelledHandler(t *testing.T) {
	store := newBlockingStore(false)
	defer store.unblock()
	srv, client := startStoppableServer(t, store)

	result := callInBackground(client)
	<-store.entered

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	stopGRPC(ctx, srv, time.Second)

	select {
	case <-store.exited:
	default:
		t.Fatal("stopGRPC вернулся, пока прерванный обработчик ещё обращается к хранилищу")
	}
	require.Error(t, <-result)
}
