package server

import (
	"crypto/rsa"
	"net/http"
	"net/netip"
	"strings"

	"practice/internal/compress"
	"practice/internal/encryption"
	"practice/internal/handler"
	"practice/internal/hash"
	"practice/internal/logger"
	"practice/internal/storage"
	"practice/internal/subnet"

	"github.com/go-chi/chi/v5"
)

func NewRouter(store storage.MetricStorage, auditor handler.Auditor, pinger handler.Pinger, key string, privateKey *rsa.PrivateKey, trustedSubnet netip.Prefix) http.Handler {
	h := handler.NewHandler(store, auditor)
	fail := hash.Error(key)

	r := chi.NewRouter()
	r.Use(logger.RequestLogger)
	r.Use(onlyMetricWrites(subnet.Middleware(trustedSubnet, fail)))
	r.Use(encryption.Middleware(privateKey, fail))
	r.Use(compress.Middleware(fail))
	r.Use(hash.Middleware(key))
	r.Get("/", h.ListHandler)

	r.Post("/update", h.UpdateJSONHandler)
	r.Post("/update/", h.UpdateJSONHandler)
	r.Post("/value", h.ValueJSONHandler)
	r.Post("/value/", h.ValueJSONHandler)

	r.Post("/updates", h.UpdatesJSONHandler)
	r.Post("/updates/", h.UpdatesJSONHandler)

	// Текстовые эндпоинты инкрементов 1-5 остаются нетронутыми.
	r.Post("/update/{type}/{name}/{value}", h.UpdateHandler)
	r.Get("/value/{type}/{name}", h.ValueHandler)

	ph := handler.NewPingHandler(pinger)
	r.Get("/ping", ph.Ping)
	r.Get("/ping/", ph.Ping)

	return r
}

func onlyMetricWrites(mw func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		guarded := mw(next)
		return http.HandlerFunc(func(res http.ResponseWriter, req *http.Request) {
			if isMetricWrite(req) {
				guarded.ServeHTTP(res, req)
				return
			}
			next.ServeHTTP(res, req)
		})
	}
}

func isMetricWrite(req *http.Request) bool {
	if req.Method != http.MethodPost {
		return false
	}
	p := req.URL.Path
	return p == "/update" || p == "/updates" || p == "/updates/" || strings.HasPrefix(p, "/update/")
}
