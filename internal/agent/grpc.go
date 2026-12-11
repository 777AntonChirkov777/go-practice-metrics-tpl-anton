package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"practice/internal/logger"
	"practice/internal/model"
	pb "practice/internal/proto"
	"practice/internal/retry"
	"practice/internal/subnet"

	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const defaultGRPCTimeout = 5 * time.Second

type Option func(*Agent)

func WithGRPC(conn grpc.ClientConnInterface, address string) Option {
	return func(a *Agent) {
		a.grpcClient = pb.NewMetricsClient(conn)
		a.grpcAddress = address
		a.realIP = resolveGRPCRealIP(address)
		a.send = a.sendGRPC
	}
}

func NewGRPCConn(address string) (*grpc.ClientConn, error) {
	return grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
}

func (a *Agent) sendGRPC(ctx context.Context, batch []model.Metrics) error {
	req, err := toUpdateRequest(batch)
	if err != nil {
		logger.Log.Info("build grpc request failed",
			zap.Int("metrics", len(batch)), zap.Error(err))
		return err
	}

	err = retry.Do(ctx, "agent.sendGRPC", a.retryDelays, isRetriableGRPC,
		func(ctx context.Context) error {
			return a.updateMetrics(ctx, req)
		})
	if err != nil {
		logger.Log.Info("send batch failed",
			zap.String("grpc_address", a.grpcAddress), zap.Error(err))
	}

	return err
}

func (a *Agent) updateMetrics(ctx context.Context, req *pb.UpdateMetricsRequest) error {
	attemptCtx, cancel := context.WithTimeout(ctx, a.grpcTimeout)
	defer cancel()

	if a.realIP != "" {
		attemptCtx = metadata.AppendToOutgoingContext(attemptCtx, subnet.MetadataKey, a.realIP)
	}

	_, err := a.grpcClient.UpdateMetrics(attemptCtx, req, grpc.UseCompressor(gzip.Name))
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func toUpdateRequest(batch []model.Metrics) (*pb.UpdateMetricsRequest, error) {
	metrics := make([]*pb.Metric, 0, len(batch))
	for _, w := range batch {
		m, err := w.ToDomain()
		if err != nil {
			return nil, fmt.Errorf("metric %q: %w", w.ID, err)
		}

		switch model.MetricType(m.MType) {
		case model.Gauge:
			metrics = append(metrics, &pb.Metric{Id: m.ID, Type: pb.Metric_GAUGE, Value: m.Value})
		case model.Counter:
			metrics = append(metrics, &pb.Metric{Id: m.ID, Type: pb.Metric_COUNTER, Delta: m.Delta})
		}
	}
	return &pb.UpdateMetricsRequest{Metrics: metrics}, nil
}

func isRetriableGRPC(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}

	switch status.Code(err) {
	case codes.Unavailable, codes.ResourceExhausted, codes.Aborted, codes.Internal, codes.DeadlineExceeded:
		return true
	default:
		return false
	}
}
