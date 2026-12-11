package subnet

import (
	"context"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestUnaryInterceptor(t *testing.T) {
	ipv4 := netip.MustParsePrefix("10.0.0.0/8")
	ipv6 := netip.MustParsePrefix("fd00::/8")

	tests := []struct {
		name    string
		trusted netip.Prefix
		values  []string
		noMD    bool
		allowed bool
	}{
		{name: "no subnet without metadata", trusted: netip.Prefix{}, noMD: true, allowed: true},
		{name: "no subnet with garbage", trusted: netip.Prefix{}, values: []string{"abc"}, allowed: true},
		{name: "inside subnet", trusted: ipv4, values: []string{"10.1.2.3"}, allowed: true},
		{name: "surrounding spaces", trusted: ipv4, values: []string{" 10.1.2.3 "}, allowed: true},
		{name: "ipv4-mapped ipv6", trusted: ipv4, values: []string{"::ffff:10.0.0.1"}, allowed: true},
		{name: "outside subnet", trusted: ipv4, values: []string{"192.168.1.1"}},
		{name: "no metadata", trusted: ipv4, noMD: true},
		{name: "metadata without key", trusted: ipv4},
		{name: "not an address", trusted: ipv4, values: []string{"abc"}},
		{name: "address list in one value", trusted: ipv4, values: []string{"10.0.0.1, 10.0.0.2"}},
		{name: "two values", trusted: ipv4, values: []string{"10.0.0.1", "10.0.0.2"}},
		{name: "ipv4 in ipv6 subnet", trusted: ipv6, values: []string{"10.0.0.1"}},
		{name: "ipv6 inside ipv6 subnet", trusted: ipv6, values: []string{"fd12::1"}, allowed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			if !tt.noMD {
				md := metadata.MD{}
				for _, v := range tt.values {
					md.Append(MetadataKey, v)
				}
				ctx = metadata.NewIncomingContext(ctx, md)
			}

			called := false
			handler := func(context.Context, any) (any, error) {
				called = true
				return "ok", nil
			}
			info := &grpc.UnaryServerInfo{FullMethod: "/metrics.Metrics/UpdateMetrics"}

			resp, err := UnaryInterceptor(tt.trusted)(ctx, "req", info, handler)

			if tt.allowed {
				require.NoError(t, err)
				assert.True(t, called)
				assert.Equal(t, "ok", resp)
				return
			}
			assert.False(t, called)
			assert.Nil(t, resp)
			assert.Equal(t, codes.PermissionDenied, status.Code(err))
		})
	}
}
