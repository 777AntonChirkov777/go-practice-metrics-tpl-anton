package server_test

import (
	"bytes"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"practice/internal/encryption"
	"practice/internal/hash"
	"practice/internal/server"
	"practice/internal/storage"
	"practice/internal/subnet"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRouterSignsEarlyRejections(t *testing.T) {
	plain := mustJSON(testBatch())
	priv := routerPrivateKey(t)

	tests := []struct {
		name    string
		priv    *rsa.PrivateKey
		trusted netip.Prefix
		req     func() *http.Request
		code    int
		body    string
	}{
		{
			name:    "untrusted subnet",
			trusted: testSubnet,
			req: func() *http.Request {
				return writeRequest(http.MethodPost, "/updates/", plain, untrustedIP)
			},
			code: http.StatusForbidden,
			body: "forbidden\n",
		},
		{
			name: "plain body to encrypting server",
			priv: priv,
			req: func() *http.Request {
				return writeRequest(http.MethodPost, "/updates/", plain, "")
			},
			code: http.StatusBadRequest,
			body: "encrypted request body required\n",
		},
		{
			name: "undecryptable body",
			priv: priv,
			req: func() *http.Request {
				req := writeRequest(http.MethodPost, "/updates/", bytes.Repeat([]byte{1}, 512), "")
				req.Header.Set(encryption.Header, encryption.Scheme)
				return req
			},
			code: http.StatusBadRequest,
			body: "cannot decrypt request body\n",
		},
		{
			name: "encryption not configured",
			req: func() *http.Request {
				req := writeRequest(http.MethodPost, "/updates/", plain, "")
				req.Header.Set(encryption.Header, encryption.Scheme)
				return req
			},
			code: http.StatusBadRequest,
			body: "encryption is not configured\n",
		},
		{
			name: "invalid gzip body",
			req: func() *http.Request {
				req := writeRequest(http.MethodPost, "/updates/", plain, "")
				req.Header.Set("Content-Encoding", "gzip")
				return req
			},
			code: http.StatusBadRequest,
			body: "invalid gzip body\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			signed := server.NewRouter(storage.NewMemStorage(), nullAuditor{}, nil, routerTestKey, tt.priv, tt.trusted)
			rec := serveRouter(signed, tt.req())
			require.Equal(t, tt.code, rec.Code)
			assert.Equal(t, tt.body, rec.Body.String())
			assert.Equal(t, hash.Sum(routerTestKey, rec.Body.Bytes()), rec.Header().Get(hash.Header))

			unsigned := server.NewRouter(storage.NewMemStorage(), nullAuditor{}, nil, "", tt.priv, tt.trusted)
			rec = serveRouter(unsigned, tt.req())
			require.Equal(t, tt.code, rec.Code)
			assert.Empty(t, rec.Header().Values(hash.Header))
		})
	}
}

func TestRouterReadFromUntrustedAddressStaysSigned(t *testing.T) {
	r := server.NewRouter(storage.NewMemStorage(), nullAuditor{}, nil, routerTestKey, nil, testSubnet)

	req := httptest.NewRequest(http.MethodGet, "/value/counter/missing", nil)
	req.Header.Set(subnet.Header, untrustedIP)
	rec := serveRouter(r, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, hash.Sum(routerTestKey, rec.Body.Bytes()), rec.Header().Get(hash.Header))
}
