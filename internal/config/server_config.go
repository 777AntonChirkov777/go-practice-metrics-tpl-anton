package config

import (
	"time"

	"practice/internal/config/env"
	"practice/internal/config/file"
	"practice/internal/config/flag"

	"github.com/creasty/defaults"
)

type ServerConfig struct {
	Address         string        `default:"localhost:8080"`
	StoreInterval   time.Duration `default:"300s"`
	FileStoragePath string        `default:"metrics-db.json"`
	Restore         bool          `default:"true"`
	DatabaseDSN     string
	Key             string
	AuditFile       string
	AuditURL        string
	CryptoKey       string
	TrustedSubnet   string
	GRPCAddress     string
}

func GetServerConfig(args []string) (*ServerConfig, error) {
	cfg := &ServerConfig{}

	if err := defaults.Set(cfg); err != nil {
		return nil, err
	}

	flagCfg, err := flag.ParseServerFlags(args)
	if err != nil {
		return nil, err
	}

	envCfg, err := env.GetServerConfigEnv()
	if err != nil {
		return nil, err
	}

	path := flagCfg.ConfigPath
	if envCfg.Config != nil && *envCfg.Config != "" {
		path = *envCfg.Config
	}

	var fileCfg *file.ServerConfigFile
	if path != "" {
		fileCfg, err = file.LoadServerConfig(path)
		if err != nil {
			return nil, err
		}
	}

	// Слой флагов. Значения по умолчанию флагов совпадают с дефолтами cfg,
	// поэтому их применение при отсутствии флагов не меняет дефолты.
	applyServerFlags(cfg, flagCfg, allFlags)
	if fileCfg != nil {
		applyServerFile(cfg, fileCfg)
	}
	applyServerFlags(cfg, flagCfg, flagCfg.IsSet)
	applyServerEnv(cfg, envCfg)

	return cfg, nil
}

func applyServerFlags(cfg *ServerConfig, f *flag.ServerConfigFlag, pick func(name string) bool) {
	if pick("a") {
		cfg.Address = f.Address
	}
	if pick("i") {
		cfg.StoreInterval = time.Duration(f.StoreInterval) * time.Second
	}
	if pick("f") {
		cfg.FileStoragePath = f.FileStoragePath
	}
	if pick("r") {
		cfg.Restore = f.Restore
	}
	if pick("d") {
		cfg.DatabaseDSN = f.DatabaseDSN
	}
	if pick("k") {
		cfg.Key = f.Key
	}
	if pick("audit-file") {
		cfg.AuditFile = f.AuditFile
	}
	if pick("audit-url") {
		cfg.AuditURL = f.AuditURL
	}
	if pick("crypto-key") {
		cfg.CryptoKey = f.CryptoKey
	}
	if pick("t") {
		cfg.TrustedSubnet = f.TrustedSubnet
	}
	if pick("grpc-address") {
		cfg.GRPCAddress = f.GRPCAddress
	}
}

func applyServerFile(cfg *ServerConfig, f *file.ServerConfigFile) {
	setIf(&cfg.Address, f.Address)
	if f.StoreInterval != nil {
		cfg.StoreInterval = time.Duration(*f.StoreInterval)
	}
	setIf(&cfg.FileStoragePath, f.StoreFile)
	setIf(&cfg.Restore, f.Restore)
	setIf(&cfg.DatabaseDSN, f.DatabaseDSN)
	setIf(&cfg.Key, f.Key)
	setIf(&cfg.AuditFile, f.AuditFile)
	setIf(&cfg.AuditURL, f.AuditURL)
	setIf(&cfg.CryptoKey, f.CryptoKey)
	setIf(&cfg.TrustedSubnet, f.TrustedSubnet)
	setIf(&cfg.GRPCAddress, f.GRPCAddress)
}

func applyServerEnv(cfg *ServerConfig, envCfg *env.ServerConfigEnv) {
	// Слой окружения. Переопределяем только присутствующие (не-nil) поля.
	if envCfg.Address != nil && *envCfg.Address != "" {
		cfg.Address = *envCfg.Address
	}
	if envCfg.StoreInterval != nil {
		cfg.StoreInterval = time.Duration(*envCfg.StoreInterval) * time.Second
	}
	if envCfg.FileStoragePath != nil && *envCfg.FileStoragePath != "" {
		cfg.FileStoragePath = *envCfg.FileStoragePath
	}
	if envCfg.Restore != nil {
		cfg.Restore = *envCfg.Restore
	}
	if envCfg.DatabaseDSN != nil && *envCfg.DatabaseDSN != "" {
		cfg.DatabaseDSN = *envCfg.DatabaseDSN
	}
	if envCfg.Key != nil && *envCfg.Key != "" {
		cfg.Key = *envCfg.Key
	}
	if envCfg.AuditFile != nil && *envCfg.AuditFile != "" {
		cfg.AuditFile = *envCfg.AuditFile
	}
	if envCfg.AuditURL != nil && *envCfg.AuditURL != "" {
		cfg.AuditURL = *envCfg.AuditURL
	}
	if envCfg.CryptoKey != nil && *envCfg.CryptoKey != "" {
		cfg.CryptoKey = *envCfg.CryptoKey
	}
	if envCfg.TrustedSubnet != nil && *envCfg.TrustedSubnet != "" {
		cfg.TrustedSubnet = *envCfg.TrustedSubnet
	}
	if envCfg.GRPCAddress != nil && *envCfg.GRPCAddress != "" {
		cfg.GRPCAddress = *envCfg.GRPCAddress
	}
}
