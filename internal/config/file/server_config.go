package file

import (
	"errors"
	"fmt"
	"time"
)

type ServerConfigFile struct {
	Address       *string   `json:"address"`
	Restore       *bool     `json:"restore"`
	StoreInterval *Duration `json:"store_interval"`
	StoreFile     *string   `json:"store_file"`
	DatabaseDSN   *string   `json:"database_dsn"`
	CryptoKey     *string   `json:"crypto_key"`
	Key           *string   `json:"key"`
	AuditFile     *string   `json:"audit_file"`
	AuditURL      *string   `json:"audit_url"`
	TrustedSubnet *string   `json:"trusted_subnet"`
	GRPCAddress   *string   `json:"grpc_address"`
}

func LoadServerConfig(path string) (*ServerConfigFile, error) {
	cfg := &ServerConfigFile{}
	if err := load(path, cfg, cfg.validate); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *ServerConfigFile) validate() error {
	if c.Address != nil && *c.Address == "" {
		return errors.New("address не может быть пустым")
	}
	if c.StoreInterval != nil && *c.StoreInterval < 0 {
		return fmt.Errorf("store_interval не может быть отрицательным: %s", time.Duration(*c.StoreInterval))
	}
	return nil
}
