package file

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestDurationUnmarshalJSON(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    time.Duration
		wantErr bool
	}{
		{name: "seconds", input: `"1s"`, want: time.Second},
		{name: "milliseconds", input: `"500ms"`, want: 500 * time.Millisecond},
		{name: "minutes", input: `"5m"`, want: 5 * time.Minute},
		{name: "number", input: `300`, wantErr: true},
		{name: "garbage", input: `"abc"`, wantErr: true},
		{name: "bare number string", input: `"300"`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var d Duration
			err := json.Unmarshal([]byte(tt.input), &d)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, time.Duration(d))
		})
	}
}

func TestLoadServerConfig_TaskExample(t *testing.T) {
	path := writeConfig(t, `{
		"address": "localhost:8080",
		"restore": true,
		"store_interval": "1s",
		"store_file": "/path/to/file.db",
		"database_dsn": "",
		"crypto_key": "/path/to/key.pem"
	}`)

	cfg, err := LoadServerConfig(path)
	require.NoError(t, err)

	require.NotNil(t, cfg.Address)
	assert.Equal(t, "localhost:8080", *cfg.Address)
	require.NotNil(t, cfg.Restore)
	assert.True(t, *cfg.Restore)
	require.NotNil(t, cfg.StoreInterval)
	assert.Equal(t, time.Second, time.Duration(*cfg.StoreInterval))
	require.NotNil(t, cfg.StoreFile)
	assert.Equal(t, "/path/to/file.db", *cfg.StoreFile)
	require.NotNil(t, cfg.DatabaseDSN)
	assert.Empty(t, *cfg.DatabaseDSN)
	require.NotNil(t, cfg.CryptoKey)
	assert.Equal(t, "/path/to/key.pem", *cfg.CryptoKey)
	assert.Nil(t, cfg.Key)
	assert.Nil(t, cfg.AuditFile)
	assert.Nil(t, cfg.AuditURL)
}

func TestLoadServerConfig_AllKeys(t *testing.T) {
	path := writeConfig(t, `{
		"address": "localhost:9090",
		"restore": false,
		"store_interval": "0s",
		"store_file": "",
		"database_dsn": "postgres://u:p@localhost:5432/db",
		"crypto_key": "private.pem",
		"key": "secret",
		"audit_file": "audit.jsonl",
		"audit_url": "http://collector:9000/audit",
		"trusted_subnet": "10.0.0.0/8"
	}`)

	cfg, err := LoadServerConfig(path)
	require.NoError(t, err)

	assert.Equal(t, "localhost:9090", *cfg.Address)
	assert.False(t, *cfg.Restore)
	assert.Equal(t, time.Duration(0), time.Duration(*cfg.StoreInterval))
	assert.Empty(t, *cfg.StoreFile)
	assert.Equal(t, "postgres://u:p@localhost:5432/db", *cfg.DatabaseDSN)
	assert.Equal(t, "private.pem", *cfg.CryptoKey)
	assert.Equal(t, "secret", *cfg.Key)
	assert.Equal(t, "audit.jsonl", *cfg.AuditFile)
	assert.Equal(t, "http://collector:9000/audit", *cfg.AuditURL)
	assert.Equal(t, "10.0.0.0/8", *cfg.TrustedSubnet)
}

func TestLoadServerConfig_NullAndUnknownKeys(t *testing.T) {
	path := writeConfig(t, `{
		"address": null,
		"store_interval": null,
		"restore": null,
		"report_interval": "1s",
		"store_intreval": "5s"
	}`)

	cfg, err := LoadServerConfig(path)
	require.NoError(t, err)
	assert.Equal(t, &ServerConfigFile{}, cfg)
}

func TestLoadServerConfig_KeysAreCaseSensitive(t *testing.T) {
	path := writeConfig(t, `{
		"ADDRESS": "",
		"Store_Interval": "-1s",
		"Restore": "yes",
		"Key": "secret"
	}`)

	cfg, err := LoadServerConfig(path)
	require.NoError(t, err)
	assert.Equal(t, &ServerConfigFile{}, cfg)
}

func TestLoadServerConfig_ExactKeyWinsOverOtherCase(t *testing.T) {
	for _, content := range []string{
		`{"address": "localhost:7001", "ADDRESS": "localhost:7002"}`,
		`{"ADDRESS": "localhost:7002", "address": "localhost:7001"}`,
	} {
		cfg, err := LoadServerConfig(writeConfig(t, content))
		require.NoError(t, err)
		require.NotNil(t, cfg.Address)
		assert.Equal(t, "localhost:7001", *cfg.Address)
	}
}

func TestLoadServerConfig_EmptyObject(t *testing.T) {
	cfg, err := LoadServerConfig(writeConfig(t, ` {} `))
	require.NoError(t, err)
	assert.Equal(t, &ServerConfigFile{}, cfg)
}

func TestLoadServerConfig_Errors(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "comments", content: "{\n\"address\": \"localhost:8080\" // аналог ADDRESS\n}"},
		{name: "invalid json", content: `{"address": "localhost:8080",}`},
		{name: "trailing data", content: `{"address": "localhost:8080"} {}`},
		{name: "empty file", content: ``},
		{name: "array document", content: `[]`},
		{name: "null document", content: `null`},
		{name: "string document", content: `"localhost:8080"`},
		{name: "restore as string", content: `{"restore": "yes"}`},
		{name: "address as number", content: `{"address": 8080}`},
		{name: "store_interval as number", content: `{"store_interval": 300}`},
		{name: "store_interval garbage", content: `{"store_interval": "often"}`},
		{name: "empty address", content: `{"address": ""}`},
		{name: "negative store_interval", content: `{"store_interval": "-1s"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.content)
			cfg, err := LoadServerConfig(path)
			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), path)
		})
	}
}

func TestLoadServerConfig_MissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.json")
	cfg, err := LoadServerConfig(path)
	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.ErrorIs(t, err, os.ErrNotExist)
	assert.Contains(t, err.Error(), path)
}

func TestLoadAgentConfig_TaskExample(t *testing.T) {
	path := writeConfig(t, `{
		"address": "localhost:8080",
		"report_interval": "1s",
		"poll_interval": "1s",
		"crypto_key": "/path/to/key.pem"
	}`)

	cfg, err := LoadAgentConfig(path)
	require.NoError(t, err)

	assert.Equal(t, "localhost:8080", *cfg.Address)
	assert.Equal(t, time.Second, time.Duration(*cfg.ReportInterval))
	assert.Equal(t, time.Second, time.Duration(*cfg.PollInterval))
	assert.Equal(t, "/path/to/key.pem", *cfg.CryptoKey)
	assert.Nil(t, cfg.Key)
	assert.Nil(t, cfg.RateLimit)
}

func TestLoadAgentConfig_AllKeys(t *testing.T) {
	path := writeConfig(t, `{
		"address": "localhost:9090",
		"report_interval": "1500ms",
		"poll_interval": "2s",
		"crypto_key": "public.pem",
		"key": "",
		"rate_limit": 3
	}`)

	cfg, err := LoadAgentConfig(path)
	require.NoError(t, err)

	assert.Equal(t, "localhost:9090", *cfg.Address)
	assert.Equal(t, 1500*time.Millisecond, time.Duration(*cfg.ReportInterval))
	assert.Equal(t, 2*time.Second, time.Duration(*cfg.PollInterval))
	assert.Equal(t, "public.pem", *cfg.CryptoKey)
	require.NotNil(t, cfg.Key)
	assert.Empty(t, *cfg.Key)
	assert.Equal(t, 3, *cfg.RateLimit)
}

func TestLoadAgentConfig_NullAndUnknownKeys(t *testing.T) {
	path := writeConfig(t, `{
		"rate_limit": null,
		"poll_interval": null,
		"restore": true,
		"store_interval": "1s",
		"trusted_subnet": "10.0.0.0/8"
	}`)

	cfg, err := LoadAgentConfig(path)
	require.NoError(t, err)
	assert.Equal(t, &AgentConfigFile{}, cfg)
}

func TestLoadAgentConfig_KeysAreCaseSensitive(t *testing.T) {
	path := writeConfig(t, `{
		"ADDRESS": "localhost:7002",
		"Rate_Limit": 0,
		"Key": "secret",
		"POLL_INTERVAL": "0s",
		"rate_limit": 2
	}`)

	cfg, err := LoadAgentConfig(path)
	require.NoError(t, err)

	assert.Nil(t, cfg.Address)
	assert.Nil(t, cfg.Key)
	assert.Nil(t, cfg.PollInterval)
	require.NotNil(t, cfg.RateLimit)
	assert.Equal(t, 2, *cfg.RateLimit)
}

func TestLoadAgentConfig_Errors(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "comments", content: "{\"address\": \"localhost:8080\" /* ADDRESS */}"},
		{name: "invalid json", content: `{"address": }`},
		{name: "array document", content: `[{"address": "localhost:8080"}]`},
		{name: "null document", content: `null`},
		{name: "empty address", content: `{"address": ""}`},
		{name: "report_interval as number", content: `{"report_interval": 10}`},
		{name: "poll_interval garbage", content: `{"poll_interval": "fast"}`},
		{name: "zero report_interval", content: `{"report_interval": "0s"}`},
		{name: "negative report_interval", content: `{"report_interval": "-1s"}`},
		{name: "zero poll_interval", content: `{"poll_interval": "0s"}`},
		{name: "negative poll_interval", content: `{"poll_interval": "-2s"}`},
		{name: "zero rate_limit", content: `{"rate_limit": 0}`},
		{name: "negative rate_limit", content: `{"rate_limit": -1}`},
		{name: "fractional rate_limit", content: `{"rate_limit": 1.5}`},
		{name: "string rate_limit", content: `{"rate_limit": "3"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.content)
			cfg, err := LoadAgentConfig(path)
			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), path)
		})
	}
}

func TestLoadAgentConfig_MissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.json")
	_, err := LoadAgentConfig(path)
	require.Error(t, err)
	assert.ErrorIs(t, err, os.ErrNotExist)
}
