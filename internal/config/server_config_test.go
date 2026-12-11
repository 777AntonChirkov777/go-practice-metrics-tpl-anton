package config

import (
	"os"
	"testing"
	"time"
)

var serverEnvKeys = []string{"ADDRESS", "STORE_INTERVAL", "FILE_STORAGE_PATH", "RESTORE", "DATABASE_DSN", "KEY", "AUDIT_FILE", "AUDIT_URL", "CRYPTO_KEY", "TRUSTED_SUBNET", "GRPC_ADDRESS", "CONFIG"}

func resetServerEnv(t *testing.T) {
	t.Helper()
	saved := make(map[string]*string, len(serverEnvKeys))
	for _, k := range serverEnvKeys {
		if v, ok := os.LookupEnv(k); ok {
			vv := v
			saved[k] = &vv
		}
		_ = os.Unsetenv(k)
	}
	t.Cleanup(func() {
		for _, k := range serverEnvKeys {
			if v, ok := saved[k]; ok {
				_ = os.Setenv(k, *v)
			} else {
				_ = os.Unsetenv(k)
			}
		}
	})
}

func TestGetServerConfig_Defaults(t *testing.T) {
	resetServerEnv(t)

	cfg, err := GetServerConfig(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Address != "localhost:8080" {
		t.Errorf("Address = %q, want localhost:8080", cfg.Address)
	}
	if cfg.StoreInterval != 300*time.Second {
		t.Errorf("StoreInterval = %v, want 300s", cfg.StoreInterval)
	}
	if cfg.FileStoragePath != "metrics-db.json" {
		t.Errorf("FileStoragePath = %q, want metrics-db.json", cfg.FileStoragePath)
	}
	if !cfg.Restore {
		t.Errorf("Restore = %v, want true", cfg.Restore)
	}
	if cfg.DatabaseDSN != "" {
		t.Errorf("DatabaseDSN = %q, want empty", cfg.DatabaseDSN)
	}
}

func TestGetServerConfig_FlagsOnly(t *testing.T) {
	resetServerEnv(t)

	cfg, err := GetServerConfig([]string{
		"-a=localhost:9999", "-i=10", "-f=/tmp/x.json", "-r=false",
		"-d=postgres://flag:flag@localhost:5432/praktikum?sslmode=disable",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Address != "localhost:9999" {
		t.Errorf("Address = %q, want localhost:9999", cfg.Address)
	}
	if cfg.StoreInterval != 10*time.Second {
		t.Errorf("StoreInterval = %v, want 10s", cfg.StoreInterval)
	}
	if cfg.FileStoragePath != "/tmp/x.json" {
		t.Errorf("FileStoragePath = %q, want /tmp/x.json", cfg.FileStoragePath)
	}
	if cfg.Restore {
		t.Errorf("Restore = %v, want false (from flag)", cfg.Restore)
	}
	if cfg.DatabaseDSN != "postgres://flag:flag@localhost:5432/praktikum?sslmode=disable" {
		t.Errorf("DatabaseDSN = %q, want value from -d flag", cfg.DatabaseDSN)
	}
}

// Флаг -i=0 должен давать синхронный режим (0), а не подменяться дефолтом.
func TestGetServerConfig_FlagZeroInterval(t *testing.T) {
	resetServerEnv(t)

	cfg, err := GetServerConfig([]string{"-i=0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.StoreInterval != 0 {
		t.Errorf("StoreInterval = %v, want 0 (synchronous)", cfg.StoreInterval)
	}
}

// Приоритет env над флагами, но только для заданных в env полей.
func TestGetServerConfig_EnvOverridesFlagsPerField(t *testing.T) {
	resetServerEnv(t)
	_ = os.Setenv("ADDRESS", "localhost:7000")
	_ = os.Setenv("STORE_INTERVAL", "5")
	// FILE_STORAGE_PATH и RESTORE в env не заданы — должны прийти из флагов.

	cfg, err := GetServerConfig([]string{
		"-a=localhost:1111", "-i=99", "-f=/flag/path.json", "-r=false",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Address != "localhost:7000" {
		t.Errorf("Address = %q, want localhost:7000 (env wins)", cfg.Address)
	}
	if cfg.StoreInterval != 5*time.Second {
		t.Errorf("StoreInterval = %v, want 5s (env wins)", cfg.StoreInterval)
	}
	if cfg.FileStoragePath != "/flag/path.json" {
		t.Errorf("FileStoragePath = %q, want /flag/path.json (from flag)", cfg.FileStoragePath)
	}
	if cfg.Restore {
		t.Errorf("Restore = %v, want false (from flag)", cfg.Restore)
	}
}

// STORE_INTERVAL=0 из окружения — это осмысленный ноль (синхронно), а не «не задано».
func TestGetServerConfig_EnvZeroInterval(t *testing.T) {
	resetServerEnv(t)
	_ = os.Setenv("STORE_INTERVAL", "0")

	// Флаг задаёт ненулевой интервал — env=0 обязан победить.
	cfg, err := GetServerConfig([]string{"-i=300"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.StoreInterval != 0 {
		t.Errorf("StoreInterval = %v, want 0 (env=0 must win)", cfg.StoreInterval)
	}
}

// RESTORE=false из окружения — осмысленное false, а не «не задано».
func TestGetServerConfig_EnvRestoreFalse(t *testing.T) {
	resetServerEnv(t)
	_ = os.Setenv("RESTORE", "false")

	cfg, err := GetServerConfig(nil) // дефолт Restore = true
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Restore {
		t.Errorf("Restore = %v, want false (env=false must win over default true)", cfg.Restore)
	}
}

func TestGetServerConfig_EnvDatabaseDSNOverridesFlag(t *testing.T) {
	resetServerEnv(t)
	_ = os.Setenv("DATABASE_DSN", "postgres://env:env@localhost:5432/praktikum?sslmode=disable")

	cfg, err := GetServerConfig([]string{"-d=postgres://flag:flag@localhost:5432/praktikum?sslmode=disable"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.DatabaseDSN != "postgres://env:env@localhost:5432/praktikum?sslmode=disable" {
		t.Errorf("DatabaseDSN = %q, want value from env (env must win over -d)", cfg.DatabaseDSN)
	}
}

func TestGetServerConfig_EmptyEnvDatabaseDSNKeepsFlag(t *testing.T) {
	resetServerEnv(t)
	_ = os.Setenv("DATABASE_DSN", "")

	cfg, err := GetServerConfig([]string{"-d=postgres://flag:flag@localhost:5432/praktikum?sslmode=disable"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.DatabaseDSN != "postgres://flag:flag@localhost:5432/praktikum?sslmode=disable" {
		t.Errorf("DatabaseDSN = %q, want value from -d flag (empty env is ignored)", cfg.DatabaseDSN)
	}
}

// Полный «автотестовый» сценарий: конфигурация только из env, без флагов.
func TestGetServerConfig_EnvOnlyLikeAutotest(t *testing.T) {
	resetServerEnv(t)
	_ = os.Setenv("ADDRESS", "localhost:33807")
	_ = os.Setenv("RESTORE", "true")
	_ = os.Setenv("STORE_INTERVAL", "2")
	_ = os.Setenv("FILE_STORAGE_PATH", "/tmp/metrics-db.json")
	_ = os.Setenv("DATABASE_DSN", "postgres://postgres:postgres@postgres:5432/praktikum?sslmode=disable")

	cfg, err := GetServerConfig(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Address != "localhost:33807" {
		t.Errorf("Address = %q, want localhost:33807", cfg.Address)
	}
	if cfg.StoreInterval != 2*time.Second {
		t.Errorf("StoreInterval = %v, want 2s", cfg.StoreInterval)
	}
	if cfg.FileStoragePath != "/tmp/metrics-db.json" {
		t.Errorf("FileStoragePath = %q, want /tmp/metrics-db.json", cfg.FileStoragePath)
	}
	if !cfg.Restore {
		t.Errorf("Restore = %v, want true", cfg.Restore)
	}
	if cfg.DatabaseDSN != "postgres://postgres:postgres@postgres:5432/praktikum?sslmode=disable" {
		t.Errorf("DatabaseDSN = %q, want value from env", cfg.DatabaseDSN)
	}
}

func TestGetServerConfig_KeyFromFlag(t *testing.T) {
	resetServerEnv(t)

	cfg, err := GetServerConfig([]string{"-k=secret"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Key != "secret" {
		t.Errorf("Key = %q, want secret", cfg.Key)
	}
}

func TestGetServerConfig_KeyFromEnvOnly(t *testing.T) {
	resetServerEnv(t)
	t.Setenv("KEY", "secret")

	cfg, err := GetServerConfig(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Key != "secret" {
		t.Errorf("Key = %q, want secret", cfg.Key)
	}
}

func TestGetServerConfig_EnvKeyOverridesFlag(t *testing.T) {
	resetServerEnv(t)
	t.Setenv("KEY", "secret")

	cfg, err := GetServerConfig([]string{"-k=invalidkey"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Key != "secret" {
		t.Errorf("Key = %q, want secret: окружение обязано перекрывать флаг -k", cfg.Key)
	}
}

func TestGetServerConfig_NoKey(t *testing.T) {
	resetServerEnv(t)

	cfg, err := GetServerConfig(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Key != "" {
		t.Errorf("Key = %q, want empty", cfg.Key)
	}
}

func TestGetServerConfig_AuditFromFlags(t *testing.T) {
	resetServerEnv(t)

	cfg, err := GetServerConfig([]string{"-audit-file=/flag/audit.jsonl", "-audit-url=http://flag:9000/audit"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.AuditFile != "/flag/audit.jsonl" {
		t.Errorf("AuditFile = %q, want /flag/audit.jsonl", cfg.AuditFile)
	}
	if cfg.AuditURL != "http://flag:9000/audit" {
		t.Errorf("AuditURL = %q, want http://flag:9000/audit", cfg.AuditURL)
	}
}

func TestGetServerConfig_AuditFromEnvOnly(t *testing.T) {
	resetServerEnv(t)
	t.Setenv("AUDIT_FILE", "/env/audit.jsonl")
	t.Setenv("AUDIT_URL", "http://env:9000/audit")

	cfg, err := GetServerConfig(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.AuditFile != "/env/audit.jsonl" {
		t.Errorf("AuditFile = %q, want /env/audit.jsonl", cfg.AuditFile)
	}
	if cfg.AuditURL != "http://env:9000/audit" {
		t.Errorf("AuditURL = %q, want http://env:9000/audit", cfg.AuditURL)
	}
}

func TestGetServerConfig_EnvAuditOverridesFlags(t *testing.T) {
	resetServerEnv(t)
	t.Setenv("AUDIT_FILE", "/env/audit.jsonl")
	t.Setenv("AUDIT_URL", "http://env:9000/audit")

	cfg, err := GetServerConfig([]string{"-audit-file=/flag/audit.jsonl", "-audit-url=http://flag:9000/audit"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.AuditFile != "/env/audit.jsonl" {
		t.Errorf("AuditFile = %q, want /env/audit.jsonl: окружение обязано перекрывать флаг", cfg.AuditFile)
	}
	if cfg.AuditURL != "http://env:9000/audit" {
		t.Errorf("AuditURL = %q, want http://env:9000/audit: окружение обязано перекрывать флаг", cfg.AuditURL)
	}
}

func TestGetServerConfig_AuditNotConfigured(t *testing.T) {
	resetServerEnv(t)

	cfg, err := GetServerConfig(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.AuditFile != "" {
		t.Errorf("AuditFile = %q, want empty", cfg.AuditFile)
	}
	if cfg.AuditURL != "" {
		t.Errorf("AuditURL = %q, want empty", cfg.AuditURL)
	}
}

func TestGetServerConfig_CryptoKeyFromFlag(t *testing.T) {
	resetServerEnv(t)

	cfg, err := GetServerConfig([]string{"-crypto-key=private.pem"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.CryptoKey != "private.pem" {
		t.Errorf("CryptoKey = %q, want private.pem", cfg.CryptoKey)
	}
}

func TestGetServerConfig_CryptoKeyFromEnvOnly(t *testing.T) {
	resetServerEnv(t)
	t.Setenv("CRYPTO_KEY", "env.pem")

	cfg, err := GetServerConfig(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.CryptoKey != "env.pem" {
		t.Errorf("CryptoKey = %q, want env.pem", cfg.CryptoKey)
	}
}

func TestGetServerConfig_EnvCryptoKeyOverridesFlag(t *testing.T) {
	resetServerEnv(t)
	t.Setenv("CRYPTO_KEY", "env.pem")

	cfg, err := GetServerConfig([]string{"-crypto-key=flag.pem"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.CryptoKey != "env.pem" {
		t.Errorf("CryptoKey = %q, want env.pem", cfg.CryptoKey)
	}
}

func TestGetServerConfig_NoCryptoKey(t *testing.T) {
	resetServerEnv(t)

	cfg, err := GetServerConfig(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.CryptoKey != "" {
		t.Errorf("CryptoKey = %q, want empty", cfg.CryptoKey)
	}
}

func TestGetServerConfig_TrustedSubnet(t *testing.T) {
	tests := []struct {
		name string
		args []string
		env  *string
		want string
	}{
		{name: "not configured", want: ""},
		{name: "flag", args: []string{"-t=10.0.0.0/8"}, want: "10.0.0.0/8"},
		{name: "env only", env: ptr("192.168.0.0/16"), want: "192.168.0.0/16"},
		{name: "env overrides flag", args: []string{"-t=10.0.0.0/8"}, env: ptr("192.168.0.0/16"), want: "192.168.0.0/16"},
		{name: "empty env keeps flag", args: []string{"-t=10.0.0.0/8"}, env: ptr(""), want: "10.0.0.0/8"},
		{name: "value is not validated here", args: []string{"-t=abc"}, want: "abc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetServerEnv(t)
			if tt.env != nil {
				t.Setenv("TRUSTED_SUBNET", *tt.env)
			}

			cfg, err := GetServerConfig(tt.args)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.TrustedSubnet != tt.want {
				t.Errorf("TrustedSubnet = %q, want %q", cfg.TrustedSubnet, tt.want)
			}
		})
	}
}

func ptr(s string) *string { return &s }
