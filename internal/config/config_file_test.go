package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeConfigFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func missingConfigFile(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "missing.json")
}

func TestGetServerConfig_FileOnly(t *testing.T) {
	resetServerEnv(t)
	path := writeConfigFile(t, `{
		"address": "localhost:7001",
		"restore": false,
		"store_interval": "1s",
		"store_file": "/path/to/file.db",
		"database_dsn": "postgres://u:p@localhost:5432/db",
		"crypto_key": "/path/to/key.pem",
		"key": "secret",
		"audit_file": "audit.jsonl",
		"audit_url": "http://collector:9000/audit"
	}`)

	cfg, err := GetServerConfig([]string{"-c=" + path})
	require.NoError(t, err)

	assert.Equal(t, &ServerConfig{
		Address:         "localhost:7001",
		StoreInterval:   time.Second,
		FileStoragePath: "/path/to/file.db",
		Restore:         false,
		DatabaseDSN:     "postgres://u:p@localhost:5432/db",
		Key:             "secret",
		AuditFile:       "audit.jsonl",
		AuditURL:        "http://collector:9000/audit",
		CryptoKey:       "/path/to/key.pem",
	}, cfg)
}

func TestGetServerConfig_FileKeepsDefaultsForAbsentKeys(t *testing.T) {
	resetServerEnv(t)
	path := writeConfigFile(t, `{"address": "localhost:7001", "unknown": 1}`)

	cfg, err := GetServerConfig([]string{"-config", path})
	require.NoError(t, err)

	assert.Equal(t, "localhost:7001", cfg.Address)
	assert.Equal(t, 300*time.Second, cfg.StoreInterval)
	assert.Equal(t, "metrics-db.json", cfg.FileStoragePath)
	assert.True(t, cfg.Restore)
}

func TestGetServerConfig_EmptyStoreFileDisablesFile(t *testing.T) {
	resetServerEnv(t)
	path := writeConfigFile(t, `{"store_file": "", "store_interval": "0s"}`)

	cfg, err := GetServerConfig([]string{"-c=" + path})
	require.NoError(t, err)

	assert.Empty(t, cfg.FileStoragePath)
	assert.Equal(t, time.Duration(0), cfg.StoreInterval)
}

func TestGetServerConfig_ExplicitFlagOverridesFilePerField(t *testing.T) {
	resetServerEnv(t)
	path := writeConfigFile(t, `{"address": "localhost:7001", "store_interval": "5s", "restore": false}`)

	cfg, err := GetServerConfig([]string{"-c=" + path, "-i=10", "-r=true"})
	require.NoError(t, err)

	assert.Equal(t, "localhost:7001", cfg.Address)
	assert.Equal(t, 10*time.Second, cfg.StoreInterval)
	assert.True(t, cfg.Restore)
}

func TestGetServerConfig_EnvOverridesFlagAndFile(t *testing.T) {
	resetServerEnv(t)
	path := writeConfigFile(t, `{"address": "localhost:7001", "restore": true}`)
	t.Setenv("ADDRESS", "localhost:7003")
	t.Setenv("RESTORE", "false")

	cfg, err := GetServerConfig([]string{"-c=" + path, "-a=localhost:7002"})
	require.NoError(t, err)

	assert.Equal(t, "localhost:7003", cfg.Address)
	assert.False(t, cfg.Restore)
}

func TestGetServerConfig_EmptyEnvDoesNotOverrideFile(t *testing.T) {
	resetServerEnv(t)
	path := writeConfigFile(t, `{"key": "secret", "crypto_key": "private.pem"}`)
	t.Setenv("KEY", "")
	t.Setenv("CRYPTO_KEY", "")

	cfg, err := GetServerConfig([]string{"-c=" + path})
	require.NoError(t, err)

	assert.Equal(t, "secret", cfg.Key)
	assert.Equal(t, "private.pem", cfg.CryptoKey)
}

func TestGetServerConfig_ConfigEnvOverridesFlag(t *testing.T) {
	resetServerEnv(t)
	path := writeConfigFile(t, `{"address": "localhost:7002"}`)
	t.Setenv("CONFIG", path)

	cfg, err := GetServerConfig([]string{"-c=" + missingConfigFile(t)})
	require.NoError(t, err)

	assert.Equal(t, "localhost:7002", cfg.Address)
}

func TestGetServerConfig_EmptyConfigEnvFallsBackToFlag(t *testing.T) {
	resetServerEnv(t)
	path := writeConfigFile(t, `{"address": "localhost:7001"}`)
	t.Setenv("CONFIG", "")

	cfg, err := GetServerConfig([]string{"-c=" + path})
	require.NoError(t, err)

	assert.Equal(t, "localhost:7001", cfg.Address)
}

func TestGetServerConfig_FileErrorsAreFatal(t *testing.T) {
	tests := []struct {
		name string
		path func(t *testing.T) string
	}{
		{name: "missing file", path: missingConfigFile},
		{name: "comments", path: func(t *testing.T) string {
			return writeConfigFile(t, "{\"address\": \"localhost:8080\" // ADDRESS\n}")
		}},
		{name: "number instead of duration", path: func(t *testing.T) string {
			return writeConfigFile(t, `{"store_interval": 300}`)
		}},
		{name: "empty address", path: func(t *testing.T) string {
			return writeConfigFile(t, `{"address": ""}`)
		}},
		{name: "negative store_interval", path: func(t *testing.T) string {
			return writeConfigFile(t, `{"store_interval": "-1s"}`)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetServerEnv(t)
			t.Setenv("ADDRESS", "localhost:7003")
			path := tt.path(t)

			cfg, err := GetServerConfig([]string{"-c=" + path, "-a=localhost:7002"})
			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), path)
		})
	}
}

func TestGetServerConfig_ConfigFromEnvErrorIsFatal(t *testing.T) {
	resetServerEnv(t)
	t.Setenv("CONFIG", missingConfigFile(t))

	_, err := GetServerConfig(nil)
	require.Error(t, err)
}

func TestGetAgentConfig_FileOnly(t *testing.T) {
	clearAgentEnv(t)
	path := writeConfigFile(t, `{
		"address": "localhost:7001",
		"report_interval": "1s",
		"poll_interval": "500ms",
		"crypto_key": "/path/to/key.pem",
		"key": "secret",
		"rate_limit": 3
	}`)

	cfg, err := GetAgentConfig([]string{"-c=" + path})
	require.NoError(t, err)

	assert.Equal(t, &AgentConfig{
		Address:        "localhost:7001",
		ReportInterval: time.Second,
		PollInterval:   500 * time.Millisecond,
		Key:            "secret",
		RateLimit:      3,
		CryptoKey:      "/path/to/key.pem",
	}, cfg)
}

func TestGetAgentConfig_AbsentFlagDoesNotClobberFile(t *testing.T) {
	clearAgentEnv(t)
	path := writeConfigFile(t, `{"poll_interval": "1s"}`)

	cfg, err := GetAgentConfig([]string{"-config=" + path})
	require.NoError(t, err)

	assert.Equal(t, time.Second, cfg.PollInterval)
	assert.Equal(t, 10*time.Second, cfg.ReportInterval)
	assert.Equal(t, "localhost:8080", cfg.Address)
}

func TestGetAgentConfig_ExplicitFlagOverridesFile(t *testing.T) {
	clearAgentEnv(t)
	path := writeConfigFile(t, `{"report_interval": "1s", "poll_interval": "1s", "rate_limit": 4}`)

	cfg, err := GetAgentConfig([]string{"-c=" + path, "-r=7", "-l=2"})
	require.NoError(t, err)

	assert.Equal(t, 7*time.Second, cfg.ReportInterval)
	assert.Equal(t, time.Second, cfg.PollInterval)
	assert.Equal(t, 2, cfg.RateLimit)
}

func TestGetAgentConfig_EnvOverridesFlagAndFile(t *testing.T) {
	clearAgentEnv(t)
	path := writeConfigFile(t, `{"address": "localhost:7001", "rate_limit": 4}`)
	t.Setenv("ADDRESS", "localhost:7003")
	t.Setenv("RATE_LIMIT", "5")

	cfg, err := GetAgentConfig([]string{"-c=" + path, "-a=localhost:7002", "-l=2"})
	require.NoError(t, err)

	assert.Equal(t, "localhost:7003", cfg.Address)
	assert.Equal(t, 5, cfg.RateLimit)
}

func TestGetAgentConfig_IgnoredEnvDoesNotOverrideFile(t *testing.T) {
	clearAgentEnv(t)
	path := writeConfigFile(t, `{"key": "secret", "rate_limit": 3}`)
	t.Setenv("RATE_LIMIT", "-5")

	cfg, err := GetAgentConfig([]string{"-c=" + path})
	require.NoError(t, err)

	assert.Equal(t, "secret", cfg.Key)
	assert.Equal(t, 3, cfg.RateLimit)
}

func TestGetAgentConfig_ConfigEnvOverridesFlag(t *testing.T) {
	clearAgentEnv(t)
	path := writeConfigFile(t, `{"address": "localhost:7002"}`)
	t.Setenv("CONFIG", path)

	cfg, err := GetAgentConfig([]string{"-c=" + missingConfigFile(t)})
	require.NoError(t, err)

	assert.Equal(t, "localhost:7002", cfg.Address)
}

func TestGetAgentConfig_RejectedFlagsDropConfigFlag(t *testing.T) {
	clearAgentEnv(t)

	cfg, err := GetAgentConfig([]string{"-c=" + missingConfigFile(t), "-l=0"})
	require.NoError(t, err)

	assert.Equal(t, "localhost:8080", cfg.Address)
	assert.Equal(t, 30*time.Second, cfg.ReportInterval)
	assert.Equal(t, 1, cfg.RateLimit)
}

func TestGetAgentConfig_RejectedFlagsKeepConfigEnv(t *testing.T) {
	clearAgentEnv(t)
	path := writeConfigFile(t, `{"poll_interval": "1s", "rate_limit": 3}`)
	t.Setenv("CONFIG", path)

	cfg, err := GetAgentConfig([]string{"-l=0", "-a=localhost:9999"})
	require.NoError(t, err)

	assert.Equal(t, time.Second, cfg.PollInterval)
	assert.Equal(t, 3, cfg.RateLimit)
	assert.Equal(t, 30*time.Second, cfg.ReportInterval)
	assert.Equal(t, "localhost:8080", cfg.Address)
}

func TestGetAgentConfig_RejectedEnvKeepsConfigFlag(t *testing.T) {
	clearAgentEnv(t)
	path := writeConfigFile(t, `{"address": "localhost:7001"}`)
	t.Setenv("REPORT_INTERVAL", "abc")
	t.Setenv("CONFIG", missingConfigFile(t))

	cfg, err := GetAgentConfig([]string{"-c=" + path})
	require.NoError(t, err)

	assert.Equal(t, "localhost:7001", cfg.Address)
}

func TestGetAgentConfig_FileErrorsAreFatal(t *testing.T) {
	tests := []struct {
		name string
		path func(t *testing.T) string
	}{
		{name: "missing file", path: missingConfigFile},
		{name: "comments", path: func(t *testing.T) string {
			return writeConfigFile(t, "{\"address\": \"localhost:8080\" // ADDRESS\n}")
		}},
		{name: "zero poll_interval", path: func(t *testing.T) string {
			return writeConfigFile(t, `{"poll_interval": "0s"}`)
		}},
		{name: "zero rate_limit", path: func(t *testing.T) string {
			return writeConfigFile(t, `{"rate_limit": 0}`)
		}},
		{name: "number instead of duration", path: func(t *testing.T) string {
			return writeConfigFile(t, `{"report_interval": 10}`)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearAgentEnv(t)
			t.Setenv("RATE_LIMIT", "3")
			t.Setenv("POLL_INTERVAL", "2")
			path := tt.path(t)

			cfg, err := GetAgentConfig([]string{"-c=" + path, "-l=3"})
			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), path)
		})
	}
}

func TestGetServerConfig_TrustedSubnetFromFile(t *testing.T) {
	tests := []struct {
		name string
		args []string
		env  *string
		want string
	}{
		{name: "file only", want: "10.0.0.0/8"},
		{name: "empty env keeps file", env: ptr(""), want: "10.0.0.0/8"},
		{name: "explicit flag overrides file", args: []string{"-t=172.16.0.0/12"}, want: "172.16.0.0/12"},
		{name: "explicit empty flag disables", args: []string{"-t="}, want: ""},
		{name: "env overrides flag and file", args: []string{"-t=172.16.0.0/12"}, env: ptr("192.168.0.0/16"), want: "192.168.0.0/16"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetServerEnv(t)
			path := writeConfigFile(t, `{"trusted_subnet": "10.0.0.0/8"}`)
			if tt.env != nil {
				t.Setenv("TRUSTED_SUBNET", *tt.env)
			}

			cfg, err := GetServerConfig(append([]string{"-c=" + path}, tt.args...))
			require.NoError(t, err)
			assert.Equal(t, tt.want, cfg.TrustedSubnet)
		})
	}
}
