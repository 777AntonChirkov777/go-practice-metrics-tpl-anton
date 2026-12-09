package grpcserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"strings"

	"practice/internal/handler"
	"practice/internal/logger"
	"practice/internal/model"
	pb "practice/internal/proto"
	"practice/internal/storage"
	"practice/internal/subnet"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	_ "google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

var (
	errEmptyID   = errors.New("metric id is required")
	errNotFinite = errors.New("gauge value is not a finite number")
)

type MetricsServer struct {
	pb.UnimplementedMetricsServer
	store   storage.MetricStorage
	auditor handler.Auditor
}

func New(store storage.MetricStorage, auditor handler.Auditor, trusted netip.Prefix) *grpc.Server {
	srv := grpc.NewServer(grpc.ChainUnaryInterceptor(
		logger.UnaryServerInterceptor,
		subnet.UnaryInterceptor(trusted),
	))
	pb.RegisterMetricsServer(srv, &MetricsServer{store: store, auditor: auditor})
	return srv
}

func (s *MetricsServer) UpdateMetrics(ctx context.Context, req *pb.UpdateMetricsRequest) (*pb.UpdateMetricsResponse, error) {
	in := req.GetMetrics()
	if len(in) == 0 {
		return &pb.UpdateMetricsResponse{}, nil
	}

	batch := make([]*model.Metric, 0, len(in))
	for i, m := range in {
		dm, err := toDomain(m)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "metric %d: %v", i, err)
		}
		batch = append(batch, dm)
	}

	if err := s.store.SaveBatch(ctx, batch); err != nil {
		return nil, status.Errorf(codes.Internal, "storage error: %v", err)
	}

	if s.auditor.Enabled() {
		names := make([]string, len(batch))
		for i, m := range batch {
			names[i] = m.ID
		}
		s.auditor.Record(names, peerIP(ctx))
	}

	return &pb.UpdateMetricsResponse{}, nil
}

func toDomain(m *pb.Metric) (*model.Metric, error) {
	id := strings.TrimSpace(m.GetId())
	if id == "" {
		return nil, errEmptyID
	}

	switch m.GetType() {
	case pb.Metric_GAUGE:
		v := m.GetValue()
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, errNotFinite
		}
		return model.NewGaugeMetric(id, v), nil
	case pb.Metric_COUNTER:
		return model.NewCountMetric(id, m.GetDelta()), nil
	default:
		return nil, fmt.Errorf("%w: %d", model.ErrUnknownType, m.GetType())
	}
}

func peerIP(ctx context.Context) string {
	p, ok := peer.FromContext(ctx)
	if !ok || p.Addr == nil {
		return ""
	}

	addr := p.Addr.String()
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}
