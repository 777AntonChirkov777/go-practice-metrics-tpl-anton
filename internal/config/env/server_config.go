package env

import (
	"github.com/caarlos0/env/v11"
)

type ServerConfigEnv struct {
	Address         *string `env:"ADDRESS"`
	StoreInterval   *int    `env:"STORE_INTERVAL"`
	FileStoragePath *string `env:"FILE_STORAGE_PATH"`
	Restore         *bool   `env:"RESTORE"`
	DatabaseDSN     *string `env:"DATABASE_DSN"`
	Key             *string `env:"KEY"`
	AuditFile       *string `env:"AUDIT_FILE"`
	AuditURL        *string `env:"AUDIT_URL"`
	CryptoKey       *string `env:"CRYPTO_KEY"`
	TrustedSubnet   *string `env:"TRUSTED_SUBNET"`
	GRPCAddress     *string `env:"GRPC_ADDRESS"`
	Config          *string `env:"CONFIG"`
}

func GetServerConfigEnv() (*ServerConfigEnv, error) {
	cfg := &ServerConfigEnv{}
	if err := env.Parse(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
