package server_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"practice/internal/hash"
	"practice/internal/model"
	"practice/internal/server"
	"practice/internal/storage"
	"practice/internal/subnet"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	trustedIP   = "10.1.2.3"
	untrustedIP = "192.168.1.1"
)

var testSubnet = netip.MustParsePrefix("10.0.0.0/8")

func writeRequest(method, path string, body []byte, realIP string) *http.Request {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if realIP != "" {
		req.Header.Set(subnet.Header, realIP)
	}
	return req
}

func TestRouterTrustedSubnetGuardsWriteRoutes(t *testing.T) {
	single := mustJSON(model.NewCounterDTO(pollCountName, 1))
	batch := mustJSON(testBatch())

	routes := []struct {
		name string
		path string
		body []byte
	}{
		{name: "json", path: "/update", body: single},
		{name: "json slash", path: "/update/", body: single},
		{name: "batch", path: "/updates", body: batch},
		{name: "batch slash", path: "/updates/", body: batch},
		{name: "text", path: "/update/counter/c/1"},
	}
	for _, rt := range routes {
		t.Run(rt.name, func(t *testing.T) {
			cases := []struct {
				name   string
				realIP string
				want   int
			}{
				{name: "trusted", realIP: trustedIP, want: http.StatusOK},
				{name: "untrusted", realIP: untrustedIP, want: http.StatusForbidden},
				{name: "no header", realIP: "", want: http.StatusForbidden},
				{name: "garbage", realIP: "abc", want: http.StatusForbidden},
			}
			for _, c := range cases {
				t.Run(c.name, func(t *testing.T) {
					store := storage.NewMemStorage()
					r := server.NewRouter(store, nullAuditor{}, nil, "", nil, testSubnet)

					rec := serveRouter(r, writeRequest(http.MethodPost, rt.path, rt.body, c.realIP))
					require.Equal(t, c.want, rec.Code, rec.Body.String())
					if c.want == http.StatusForbidden {
						assert.Zero(t, storedCount(t, store))
					} else {
						assert.NotZero(t, storedCount(t, store))
					}
				})
			}
		})
	}
}

func TestRouterTrustedSubnetGuardsUnknownWritePath(t *testing.T) {
	r := server.NewRouter(storage.NewMemStorage(), nullAuditor{}, nil, "", nil, testSubnet)

	rec := serveRouter(r, writeRequest(http.MethodPost, "/update/unknown", nil, untrustedIP))
	assert.Equal(t, http.StatusForbidden, rec.Code)

	rec = serveRouter(r, writeRequest(http.MethodPost, "/update/unknown", nil, trustedIP))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestRouterTrustedSubnetLeavesReadsOpen(t *testing.T) {
	store := storage.NewMemStorage()
	r := server.NewRouter(store, nullAuditor{}, nil, "", nil, testSubnet)

	rec := serveRouter(r, writeRequest(http.MethodPost, "/update/counter/c/5", nil, trustedIP))
	require.Equal(t, http.StatusOK, rec.Code)

	rec = serveRouter(r, writeRequest(http.MethodGet, "/value/counter/c", nil, ""))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "5", rec.Body.String())

	rec = serveRouter(r, writeRequest(http.MethodPost, "/value/", []byte(`{"id":"c","type":"counter"}`), ""))
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = serveRouter(r, writeRequest(http.MethodPost, "/value", []byte(`{"id":"c","type":"counter"}`), untrustedIP))
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = serveRouter(r, writeRequest(http.MethodGet, "/", nil, ""))
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = serveRouter(r, writeRequest(http.MethodGet, "/ping", nil, ""))
	assert.NotEqual(t, http.StatusForbidden, rec.Code)
}

func TestRouterTrustedSubnetKeepsNotFoundAndMethodNotAllowed(t *testing.T) {
	for _, trusted := range []netip.Prefix{{}, testSubnet} {
		r := server.NewRouter(storage.NewMemStorage(), nullAuditor{}, nil, "", nil, trusted)

		rec := serveRouter(r, writeRequest(http.MethodPost, "/unknown", []byte(`{}`), ""))
		assert.Equal(t, http.StatusNotFound, rec.Code, trusted)

		rec = serveRouter(r, writeRequest(http.MethodGet, "/updates/", nil, ""))
		assert.Equal(t, http.StatusMethodNotAllowed, rec.Code, trusted)
	}
}

func TestRouterTrustedSubnetRejectsBeforeOtherChecks(t *testing.T) {
	plain := mustJSON(testBatch())

	t.Run("bad signature", func(t *testing.T) {
		r := server.NewRouter(storage.NewMemStorage(), nullAuditor{}, nil, routerTestKey, nil, testSubnet)

		req := writeRequest(http.MethodPost, "/updates/", plain, untrustedIP)
		req.Header.Set(hash.Header, hash.Sum("another-key", plain))
		assert.Equal(t, http.StatusForbidden, serveRouter(r, req).Code)

		req = writeRequest(http.MethodPost, "/updates/", plain, trustedIP)
		req.Header.Set(hash.Header, hash.Sum("another-key", plain))
		assert.Equal(t, http.StatusBadRequest, serveRouter(r, req).Code)
	})

	t.Run("broken gzip", func(t *testing.T) {
		r := server.NewRouter(storage.NewMemStorage(), nullAuditor{}, nil, "", nil, testSubnet)

		req := writeRequest(http.MethodPost, "/updates/", plain, untrustedIP)
		req.Header.Set("Content-Encoding", "gzip")
		assert.Equal(t, http.StatusForbidden, serveRouter(r, req).Code)
	})

	t.Run("plain body to encrypting server", func(t *testing.T) {
		r := server.NewRouter(storage.NewMemStorage(), nullAuditor{}, nil, "", routerPrivateKey(t), testSubnet)

		req := writeRequest(http.MethodPost, "/updates/", plain, untrustedIP)
		assert.Equal(t, http.StatusForbidden, serveRouter(r, req).Code)
	})
}

func TestRouterWithoutTrustedSubnetAcceptsAnyAddress(t *testing.T) {
	store := storage.NewMemStorage()
	r := server.NewRouter(store, nullAuditor{}, nil, "", nil, netip.Prefix{})

	rec := serveRouter(r, writeRequest(http.MethodPost, "/updates/", mustJSON(testBatch()), ""))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec = serveRouter(r, writeRequest(http.MethodPost, "/update/counter/c/1", nil, "abc"))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 3, storedCount(t, store))
}
