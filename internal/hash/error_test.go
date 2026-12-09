package hash

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorWithoutKeyMatchesHTTPError(t *testing.T) {
	got := httptest.NewRecorder()
	Error("")(got, "forbidden", http.StatusForbidden)

	want := httptest.NewRecorder()
	http.Error(want, "forbidden", http.StatusForbidden)

	assert.Equal(t, want.Code, got.Code)
	assert.Equal(t, want.Body.String(), got.Body.String())
	assert.Equal(t, want.Header(), got.Header())
	assert.Empty(t, got.Header().Values(Header))
}

func TestErrorWithKeySignsBody(t *testing.T) {
	tests := []struct {
		msg  string
		code int
	}{
		{msg: "forbidden", code: http.StatusForbidden},
		{msg: "invalid gzip body", code: http.StatusBadRequest},
		{msg: "", code: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.msg, func(t *testing.T) {
			rec := httptest.NewRecorder()
			Error(testKey)(rec, tt.msg, tt.code)

			assert.Equal(t, tt.code, rec.Code)
			require.NotEmpty(t, rec.Header().Get(Header))
			assert.True(t, Equal(testKey, rec.Body.Bytes(), rec.Header().Get(Header)))
			assert.Equal(t, "text/plain; charset=utf-8", rec.Header().Get("Content-Type"))
		})
	}
}
