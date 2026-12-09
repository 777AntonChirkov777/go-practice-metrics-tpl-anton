package subnet

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"

	"practice/internal/logger"

	"go.uber.org/zap"
)

const Header = "X-Real-IP"

func Parse(s string) (netip.Prefix, error) {
	if s == "" {
		return netip.Prefix{}, nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("некорректная подсеть %q, ожидается CIDR: %w", s, err)
	}
	return p.Masked(), nil
}

func Middleware(trusted netip.Prefix, fail func(http.ResponseWriter, string, int)) func(http.Handler) http.Handler {
	if !trusted.IsValid() {
		return func(next http.Handler) http.Handler { return next }
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(res http.ResponseWriter, req *http.Request) {
			values := req.Header.Values(Header)
			if len(values) == 1 && allowed(trusted, values[0]) {
				next.ServeHTTP(res, req)
				return
			}

			logger.Log.Info("request from untrusted address rejected",
				zap.Strings("x_real_ip", values),
				zap.String("path", req.URL.Path))
			fail(res, "forbidden", http.StatusForbidden)
		})
	}
}

func allowed(trusted netip.Prefix, value string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil {
		return false
	}
	return trusted.Contains(addr.Unmap())
}
