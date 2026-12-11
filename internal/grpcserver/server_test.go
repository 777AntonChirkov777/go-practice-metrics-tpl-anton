package grpcserver

import (
	"context"
	"errors"
	"math"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"practice/internal/model"
	pb "practice/internal/proto"
	"practice/internal/storage"
	"practice/internal/subnet"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type fakeAuditor struct {
	enabled bool
	mu      sync.Mutex
	events  []auditEvent
}

type auditEvent struct {
	metrics []string
	ip      string
}

func (a *fakeAuditor) Enabled() bool { return a.enabled }

func (a *fakeAuditor) Record(metrics []string, ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, auditEvent{metrics: metrics, ip: ip})
}

func (a *fakeAuditor) recorded() []auditEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]auditEvent(nil), a.events...)
}

type countingStore struct {
	storage.MetricStorage
	mu      sync.Mutex
	batches int
	fail    error
}

func (s *countingStore) SaveBatch(ctx context.Context, metrics []*model.Metric) error {
	s.mu.Lock()
	s.batches++
	s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	return s.MetricStorage.SaveBatch(ctx, metrics)
}

func (s *countingStore) saveBatchCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.batches
}

type env struct {
	store   *countingStore
	auditor *fakeAuditor
	conn    *grpc.ClientConn
	client  pb.MetricsClient
}

func startBufconn(t *testing.T, trusted netip.Prefix) *env {
	t.Helper()
	e := &env{
		store:   &countingStore{MetricStorage: storage.NewMemStorage()},
		auditor: &fakeAuditor{enabled: true},
	}

	lis := bufconn.Listen(1 << 20)
	srv := New(e.store, e.auditor, trusted)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	e.conn = conn
	e.client = pb.NewMetricsClient(conn)
	return e
}

func callCtx(t *testing.T, realIP ...string) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	for _, ip := range realIP {
		ctx = metadata.AppendToOutgoingContext(ctx, subnet.MetadataKey, ip)
	}
	return ctx
}

func gauge(id string, v float64) *pb.Metric {
	return &pb.Metric{Id: id, Type: pb.Metric_GAUGE, Value: v}
}

func counter(id string, d int64) *pb.Metric {
	return &pb.Metric{Id: id, Type: pb.Metric_COUNTER, Delta: d}
}

func stored(t *testing.T, e *env, mtype model.MetricType, id string) *model.Metric {
	t.Helper()
	m, err := e.store.Get(context.Background(), mtype, id)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	require.NoError(t, err)
	return m
}

func TestUpdateMetricsSavesBatch(t *testing.T) {
	e := startBufconn(t, netip.Prefix{})

	_, err := e.client.UpdateMetrics(callCtx(t), &pb.UpdateMetricsRequest{Metrics: []*pb.Metric{
		gauge("Alloc", 1),
		counter("PollCount", 2),
	}})
	require.NoError(t, err)

	_, err = e.client.UpdateMetrics(callCtx(t), &pb.UpdateMetricsRequest{Metrics: []*pb.Metric{
		gauge(" Alloc ", 12.5),
		counter("PollCount", 3),
		counter("PollCount", 5),
		{Id: "NoType", Value: 7},
		gauge("Zero", 0),
	}})
	require.NoError(t, err)

	assert.Equal(t, 12.5, stored(t, e, model.Gauge, "Alloc").Value)
	assert.Equal(t, int64(10), stored(t, e, model.Counter, "PollCount").Delta)
	assert.Equal(t, 7.0, stored(t, e, model.Gauge, "NoType").Value)
	assert.NotNil(t, stored(t, e, model.Gauge, "Zero"))
	assert.Equal(t, 2, e.store.saveBatchCalls())
}

func TestUpdateMetricsRejectsInvalidBatch(t *testing.T) {
	tests := []struct {
		name    string
		invalid *pb.Metric
	}{
		{name: "empty id", invalid: gauge("", 1)},
		{name: "blank id", invalid: counter("   ", 1)},
		{name: "unknown type", invalid: &pb.Metric{Id: "X", Type: pb.Metric_MType(5), Value: 1}},
		{name: "nan gauge", invalid: gauge("X", math.NaN())},
		{name: "positive inf gauge", invalid: gauge("X", math.Inf(1))},
		{name: "negative inf gauge", invalid: gauge("X", math.Inf(-1))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := startBufconn(t, netip.Prefix{})

			_, err := e.client.UpdateMetrics(callCtx(t), &pb.UpdateMetricsRequest{Metrics: []*pb.Metric{
				gauge("Valid", 1),
				tt.invalid,
			}})

			assert.Equal(t, codes.InvalidArgument, status.Code(err))
			assert.Nil(t, stored(t, e, model.Gauge, "Valid"))
			assert.Equal(t, 0, e.store.saveBatchCalls())
			assert.Empty(t, e.auditor.recorded())
		})
	}
}

func TestUpdateMetricsEmptyBatch(t *testing.T) {
	e := startBufconn(t, netip.Prefix{})

	resp, err := e.client.UpdateMetrics(callCtx(t), &pb.UpdateMetricsRequest{})

	require.NoError(t, err)
	assert.NotNil(t, resp)
	assert.Equal(t, 0, e.store.saveBatchCalls())
	assert.Empty(t, e.auditor.recorded())
}

func TestUpdateMetricsStorageFailure(t *testing.T) {
	e := startBufconn(t, netip.Prefix{})
	e.store.fail = errors.New("disk is full")

	_, err := e.client.UpdateMetrics(callCtx(t), &pb.UpdateMetricsRequest{Metrics: []*pb.Metric{gauge("Alloc", 1)}})

	assert.Equal(t, codes.Internal, status.Code(err))
	assert.Empty(t, e.auditor.recorded())
}

func TestUpdateMetricsAcceptsGzip(t *testing.T) {
	e := startBufconn(t, netip.Prefix{})

	_, err := e.client.UpdateMetrics(callCtx(t), &pb.UpdateMetricsRequest{Metrics: []*pb.Metric{gauge("Alloc", 3)}},
		grpc.UseCompressor(gzip.Name))

	require.NoError(t, err)
	assert.Equal(t, 3.0, stored(t, e, model.Gauge, "Alloc").Value)
}

func TestUpdateMetricsTrustedSubnet(t *testing.T) {
	trusted := netip.MustParsePrefix("10.0.0.0/8")
	tests := []struct {
		name     string
		realIP   []string
		metric   *pb.Metric
		wantCode codes.Code
	}{
		{name: "inside subnet", realIP: []string{"10.1.2.3"}, metric: gauge("Alloc", 1), wantCode: codes.OK},
		{name: "outside subnet", realIP: []string{"192.168.1.1"}, metric: gauge("Alloc", 1), wantCode: codes.PermissionDenied},
		{name: "no metadata", metric: gauge("Alloc", 1), wantCode: codes.PermissionDenied},
		{name: "invalid batch outside subnet", realIP: []string{"192.168.1.1"}, metric: gauge("", 1), wantCode: codes.PermissionDenied},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := startBufconn(t, trusted)

			_, err := e.client.UpdateMetrics(callCtx(t, tt.realIP...), &pb.UpdateMetricsRequest{Metrics: []*pb.Metric{tt.metric}})

			assert.Equal(t, tt.wantCode, status.Code(err))
			if tt.wantCode != codes.OK {
				assert.Equal(t, 0, e.store.saveBatchCalls())
				assert.Empty(t, e.auditor.recorded())
			}
		})
	}
}

func TestUpdateMetricsAuditUsesConnectionAddress(t *testing.T) {
	store := storage.NewMemStorage()
	auditor := &fakeAuditor{enabled: true}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := New(store, auditor, netip.Prefix{})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	_, err = pb.NewMetricsClient(conn).UpdateMetrics(callCtx(t, "203.0.113.9"), &pb.UpdateMetricsRequest{Metrics: []*pb.Metric{
		gauge("Alloc", 1),
		counter("PollCount", 1),
		gauge("Alloc", 2),
	}})
	require.NoError(t, err)

	events := auditor.recorded()
	require.Len(t, events, 1)
	assert.Equal(t, []string{"Alloc", "PollCount", "Alloc"}, events[0].metrics)
	assert.Equal(t, "127.0.0.1", events[0].ip)
}

func TestUpdateMetricsAuditDisabled(t *testing.T) {
	e := startBufconn(t, netip.Prefix{})
	e.auditor.enabled = false

	_, err := e.client.UpdateMetrics(callCtx(t), &pb.UpdateMetricsRequest{Metrics: []*pb.Metric{gauge("Alloc", 1)}})

	require.NoError(t, err)
	assert.Empty(t, e.auditor.recorded())
}

func TestReflectionIsNotRegistered(t *testing.T) {
	e := startBufconn(t, netip.Prefix{})

	stream, err := grpc_reflection_v1.NewServerReflectionClient(e.conn).ServerReflectionInfo(callCtx(t))
	require.NoError(t, err)
	_ = stream.Send(&grpc_reflection_v1.ServerReflectionRequest{
		MessageRequest: &grpc_reflection_v1.ServerReflectionRequest_ListServices{},
	})
	_, err = stream.Recv()

	assert.Equal(t, codes.Unimplemented, status.Code(err))
}
