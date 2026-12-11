package subnet

import (
	"context"
	"net/netip"

	"practice/internal/logger"

	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const MetadataKey = "x-real-ip"

func UnaryInterceptor(trusted netip.Prefix) grpc.UnaryServerInterceptor {
	if !trusted.IsValid() {
		return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			return handler(ctx, req)
		}
	}

	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		values := md.Get(MetadataKey)
		if len(values) == 1 && allowed(trusted, values[0]) {
			return handler(ctx, req)
		}

		logger.Log.Info("grpc call from untrusted address rejected",
			zap.Strings("x_real_ip", values),
			zap.String("method", info.FullMethod))
		return nil, status.Error(codes.PermissionDenied, "forbidden")
	}
}
