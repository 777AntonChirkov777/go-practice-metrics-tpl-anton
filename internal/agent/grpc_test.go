package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pb "practice/internal/proto"
	"practice/internal/subnet"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/stats"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type grpcCall struct {
	req      *pb.UpdateMetricsRequest
	realIP   []string
	encoding string
}

type fakeMetricsServer struct {
	pb.UnimplementedMetricsServer

	mu        sync.Mutex
	calls     []grpcCall
	encodings []string
	replies   []error
	hangFirst bool
}

func (f *fakeMetricsServer) TagRPC(ctx context.Context, _ *stats.RPCTagInfo) context.Context {
	return ctx
}

func (f *fakeMetricsServer) HandleRPC(_ context.Context, s stats.RPCStats) {
	if h, ok := s.(*stats.InHeader); ok && !h.Client {
		f.mu.Lock()
		f.encodings = append(f.encodings, h.Compression)
		f.mu.Unlock()
	}
}

func (f *fakeMetricsServer) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context {
	return ctx
}

func (f *fakeMetricsServer) HandleConn(context.Context, stats.ConnStats) {}

func (f *fakeMetricsServer) UpdateMetrics(ctx context.Context, req *pb.UpdateMetricsRequest) (*pb.UpdateMetricsResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)

	f.mu.Lock()
	n := len(f.calls)
	call := grpcCall{req: proto.Clone(req).(*pb.UpdateMetricsRequest), realIP: md.Get(subnet.MetadataKey)}
	if n < len(f.encodings) {
		call.encoding = f.encodings[n]
	}
	f.calls = append(f.calls, call)
	var reply error
	if n < len(f.replies) {
		reply = f.replies[n]
	}
	hang := f.hangFirst && n == 0
	f.mu.Unlock()

	if hang {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if reply != nil {
		return nil, reply
	}
	return &pb.UpdateMetricsResponse{}, nil
}

func (f *fakeMetricsServer) recorded() []grpcCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]grpcCall(nil), f.calls...)
}

func startFakeGRPC(t *testing.T, fake *fakeMetricsServer) string {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	srv := grpc.NewServer(grpc.StatsHandler(fake))
	pb.RegisterMetricsServer(srv, fake)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	return lis.Addr().String()
}

func newGRPCAgent(t *testing.T, serverURL, address string) *Agent {
	t.Helper()

	conn, err := NewGRPCConn(address)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	a := NewAgent(time.Second, time.Second, serverURL, "secret", 1, nil, WithGRPC(conn, address))
	a.retryDelays = []time.Duration{0, 0, 0}
	return a
}

func TestGRPCSendsWholeSnapshotInOneCall(t *testing.T) {
	fake := &fakeMetricsServer{}
	address := startFakeGRPC(t, fake)
	a := newGRPCAgent(t, "http://metrics.invalid", address)

	a.CollectMetrics()
	a.CollectMetrics()
	gauges, pollCount := a.GetMetrics()

	require.NoError(t, a.send(context.Background(), a.snapshot()))

	calls := fake.recorded()
	require.Len(t, calls, 1)
	assert.Equal(t, []string{"127.0.0.1"}, calls[0].realIP)
	assert.Equal(t, "gzip", calls[0].encoding)

	gotGauges := make(map[string]float64)
	var gotPollCount *int64
	for _, m := range calls[0].req.GetMetrics() {
		switch m.GetType() {
		case pb.Metric_GAUGE:
			gotGauges[m.GetId()] = m.GetValue()
		case pb.Metric_COUNTER:
			require.Equal(t, "PollCount", m.GetId())
			d := m.GetDelta()
			gotPollCount = &d
		}
	}
	assert.Equal(t, gauges, gotGauges)
	require.NotNil(t, gotPollCount)
	assert.Equal(t, pollCount, *gotPollCount)
}

func TestGRPCRetriesTemporaryFailures(t *testing.T) {
	fake := &fakeMetricsServer{replies: []error{
		status.Error(codes.Unavailable, "restarting"),
		status.Error(codes.Internal, "storage error"),
	}}
	address := startFakeGRPC(t, fake)
	a := newGRPCAgent(t, "http://metrics.invalid", address)
	a.CollectMetrics()

	require.NoError(t, a.send(context.Background(), a.snapshot()))

	calls := fake.recorded()
	require.Len(t, calls, 3)
	for _, c := range calls[1:] {
		assert.True(t, proto.Equal(calls[0].req, c.req), "повтор должен нести тот же батч")
		assert.Equal(t, calls[0].realIP, c.realIP)
	}
}

func TestGRPCPermanentFailureIsNotRetried(t *testing.T) {
	for _, code := range []codes.Code{codes.PermissionDenied, codes.InvalidArgument} {
		t.Run(code.String(), func(t *testing.T) {
			fake := &fakeMetricsServer{replies: []error{status.Error(code, "rejected")}}
			address := startFakeGRPC(t, fake)
			a := newGRPCAgent(t, "http://metrics.invalid", address)
			a.retryDelays = []time.Duration{time.Hour, time.Hour, time.Hour}
			a.CollectMetrics()

			start := time.Now()
			err := a.send(context.Background(), a.snapshot())

			assert.Equal(t, code, status.Code(err))
			assert.Len(t, fake.recorded(), 1)
			assert.Less(t, time.Since(start), 5*time.Second)
		})
	}
}

func TestGRPCAttemptTimeoutIsRetried(t *testing.T) {
	fake := &fakeMetricsServer{hangFirst: true}
	address := startFakeGRPC(t, fake)
	a := newGRPCAgent(t, "http://metrics.invalid", address)
	a.grpcTimeout = 200 * time.Millisecond
	a.CollectMetrics()

	require.NoError(t, a.send(context.Background(), a.snapshot()))

	assert.Len(t, fake.recorded(), 2)
}

func TestGRPCCanceledSendIsNotRetried(t *testing.T) {
	fake := &fakeMetricsServer{hangFirst: true}
	address := startFakeGRPC(t, fake)
	a := newGRPCAgent(t, "http://metrics.invalid", address)
	a.CollectMetrics()

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)

	err := a.send(ctx, a.snapshot())

	assert.ErrorIs(t, err, context.Canceled)
	assert.Len(t, fake.recorded(), 1)
}

func TestGRPCAgentDoesNotUseHTTP(t *testing.T) {
	var httpRequests atomic.Int64
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpRequests.Add(1)
	}))
	defer httpSrv.Close()

	fake := &fakeMetricsServer{}
	address := startFakeGRPC(t, fake)

	conn, err := NewGRPCConn(address)
	require.NoError(t, err)
	defer conn.Close()

	a := NewAgent(time.Hour, 20*time.Millisecond, httpSrv.URL, "", 1, nil, WithGRPC(conn, address))
	a.Start(t.Context())

	require.Eventually(t, func() bool { return len(fake.recorded()) > 0 }, 5*time.Second, 10*time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, a.Shutdown(ctx))

	assert.Zero(t, httpRequests.Load())
}

func TestIsRetriableGRPC(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{err: status.Error(codes.Unavailable, ""), want: true},
		{err: status.Error(codes.ResourceExhausted, ""), want: true},
		{err: status.Error(codes.Aborted, ""), want: true},
		{err: status.Error(codes.Internal, ""), want: true},
		{err: status.Error(codes.DeadlineExceeded, ""), want: true},
		{err: status.Error(codes.PermissionDenied, "")},
		{err: status.Error(codes.InvalidArgument, "")},
		{err: status.Error(codes.Unimplemented, "")},
		{err: status.Error(codes.Unauthenticated, "")},
		{err: status.Error(codes.Unknown, "")},
		{err: status.Error(codes.Canceled, "")},
		{err: context.Canceled},
		{err: context.DeadlineExceeded},
		{err: fmt.Errorf("wrapped: %w", context.Canceled)},
		{err: errors.New("plain")},
		{err: nil},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.err), func(t *testing.T) {
			assert.Equal(t, tt.want, isRetriableGRPC(tt.err))
		})
	}
}

func TestGRPCGivesUpAfterFourTemporaryFailures(t *testing.T) {
	unavailable := status.Error(codes.Unavailable, "down")
	fake := &fakeMetricsServer{replies: []error{unavailable, unavailable, unavailable, unavailable}}
	address := startFakeGRPC(t, fake)
	a := newGRPCAgent(t, "http://metrics.invalid", address)
	a.CollectMetrics()

	err := a.send(context.Background(), a.snapshot())

	assert.Equal(t, codes.Unavailable, status.Code(err))
	assert.Len(t, fake.recorded(), 4)
}

func TestGRPCUnreachableAddress(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := lis.Addr().String()
	require.NoError(t, lis.Close())

	a := newGRPCAgent(t, "http://metrics.invalid", address)
	a.CollectMetrics()

	err = a.send(context.Background(), a.snapshot())

	assert.Equal(t, codes.Unavailable, status.Code(err))
}

func TestGRPCWithoutRealIPOmitsMetadata(t *testing.T) {
	fake := &fakeMetricsServer{}
	address := startFakeGRPC(t, fake)
	a := newGRPCAgent(t, "http://metrics.invalid", address)
	a.realIP = ""
	a.CollectMetrics()

	require.NoError(t, a.send(context.Background(), a.snapshot()))

	calls := fake.recorded()
	require.Len(t, calls, 1)
	assert.Empty(t, calls[0].realIP)
}
