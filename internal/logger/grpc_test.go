package logger

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestUnaryServerInterceptor(t *testing.T) {
	tests := []struct {
		name     string
		resp     any
		err      error
		wantCode string
	}{
		{name: "success", resp: "ok", wantCode: "OK"},
		{name: "permission denied", err: status.Error(codes.PermissionDenied, "forbidden"), wantCode: "PermissionDenied"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := withObservedLog(t)
			info := &grpc.UnaryServerInfo{FullMethod: "/metrics.Metrics/UpdateMetrics"}
			handler := func(context.Context, any) (any, error) { return tt.resp, tt.err }

			resp, err := UnaryServerInterceptor(context.Background(), "req", info, handler)

			assert.Equal(t, tt.resp, resp)
			assert.Equal(t, tt.err, err)

			entries := logs.All()
			require.Len(t, entries, 1)
			assert.Equal(t, zapcore.InfoLevel, entries[0].Level)
			fields := entries[0].ContextMap()
			assert.Equal(t, "/metrics.Metrics/UpdateMetrics", fields["method"])
			assert.Equal(t, tt.wantCode, fields["code"])
			assert.Contains(t, fields, "duration")
		})
	}
}
