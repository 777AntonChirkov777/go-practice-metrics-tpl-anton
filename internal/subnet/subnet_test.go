package subnet

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    netip.Prefix
		wantErr bool
	}{
		{name: "empty disables", input: "", want: netip.Prefix{}},
		{name: "ipv4 network", input: "10.0.0.0/8", want: netip.MustParsePrefix("10.0.0.0/8")},
		{name: "host bits masked", input: "192.168.1.5/24", want: netip.MustParsePrefix("192.168.1.0/24")},
		{name: "ipv6 network", input: "fd00::/8", want: netip.MustParsePrefix("fd00::/8")},
		{name: "single host", input: "10.0.0.5/32", want: netip.MustParsePrefix("10.0.0.5/32")},
		{name: "bare address", input: "10.0.0.5", wantErr: true},
		{name: "prefix too long", input: "10.0.0.0/33", wantErr: true},
		{name: "garbage", input: "abc", wantErr: true},
		{name: "surrounding spaces", input: " 10.0.0.0/8", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.input)
			if tt.wantErr {
				require.Error(t, err)
				assert.False(t, got.IsValid())
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func serve(t *testing.T, trusted string, headers []string) (int, bool) {
	t.Helper()
	called := false
	next := http.HandlerFunc(func(res http.ResponseWriter, _ *http.Request) {
		called = true
		res.WriteHeader(http.StatusOK)
	})

	var prefix netip.Prefix
	if trusted != "" {
		prefix = netip.MustParsePrefix(trusted)
	}

	req := httptest.NewRequest(http.MethodPost, "/updates/", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	for _, h := range headers {
		req.Header.Add(Header, h)
	}
	rec := httptest.NewRecorder()
	Middleware(prefix, http.Error)(next).ServeHTTP(rec, req)
	return rec.Code, called
}

func TestMiddleware(t *testing.T) {
	tests := []struct {
		name    string
		trusted string
		headers []string
		want    int
	}{
		{name: "disabled without header", trusted: "", headers: nil, want: http.StatusOK},
		{name: "disabled with garbage", trusted: "", headers: []string{"abc"}, want: http.StatusOK},
		{name: "inside subnet", trusted: "10.0.0.0/8", headers: []string{"10.1.2.3"}, want: http.StatusOK},
		{name: "outside subnet", trusted: "10.0.0.0/8", headers: []string{"192.168.1.1"}, want: http.StatusForbidden},
		{name: "missing header ignores remote addr", trusted: "10.0.0.0/8", headers: nil, want: http.StatusForbidden},
		{name: "empty header", trusted: "10.0.0.0/8", headers: []string{""}, want: http.StatusForbidden},
		{name: "garbage", trusted: "10.0.0.0/8", headers: []string{"abc"}, want: http.StatusForbidden},
		{name: "list in one header", trusted: "10.0.0.0/8", headers: []string{"10.0.0.1, 10.0.0.2"}, want: http.StatusForbidden},
		{name: "repeated header", trusted: "10.0.0.0/8", headers: []string{"10.0.0.1", "10.0.0.2"}, want: http.StatusForbidden},
		{name: "address with port", trusted: "10.0.0.0/8", headers: []string{"10.0.0.1:8080"}, want: http.StatusForbidden},
		{name: "surrounding spaces", trusted: "10.0.0.0/8", headers: []string{" 10.0.0.1 "}, want: http.StatusOK},
		{name: "ipv4-mapped ipv6", trusted: "10.0.0.0/8", headers: []string{"::ffff:10.0.0.1"}, want: http.StatusOK},
		{name: "ipv4 in ipv6 subnet", trusted: "fd00::/8", headers: []string{"10.0.0.1"}, want: http.StatusForbidden},
		{name: "ipv6 inside", trusted: "fd00::/8", headers: []string{"fd12::1"}, want: http.StatusOK},
		{name: "ipv6 zone", trusted: "fe80::/10", headers: []string{"fe80::1%eth0"}, want: http.StatusForbidden},
		{name: "subnet boundary", trusted: "192.168.1.0/24", headers: []string{"192.168.2.0"}, want: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, called := serve(t, tt.trusted, tt.headers)
			assert.Equal(t, tt.want, code)
			assert.Equal(t, tt.want == http.StatusOK, called)
		})
	}
}
