package config

import (
	"time"

	"practice/internal/config/env"
	"practice/internal/config/file"
	"practice/internal/config/flag"
	"practice/internal/logger"

	"github.com/creasty/defaults"
	"go.uber.org/zap"
)

type AgentConfig struct {
	Address        string        `default:"localhost:8080"`
	ReportInterval time.Duration `default:"30s"`
	PollInterval   time.Duration `default:"5s"`
	Key            string
	RateLimit      int `default:"1"`
	CryptoKey      string
	GRPCAddress    string
}

func GetAgentConfig(args []string) (*AgentConfig, error) {
	cfg := &AgentConfig{}

	if err := defaults.Set(cfg); err != nil {
		return nil, err
	}

	flagCfg, err := flag.ParseAgentFlags(args)
	if err != nil {
		logger.Log.Info("флаги агента не применены", zap.Error(err))
	}

	envCfg, err := env.GetAgentConfigEnv()
	if err != nil {
		logger.Log.Info("переменные окружения агента не применены", zap.Error(err))
	}

	fileCfg, err := loadAgentFile(flagCfg, envCfg)
	if err != nil {
		return nil, err
	}

	if flagCfg != nil {
		applyAgentFlags(cfg, flagCfg, allFlags)
	}
	if fileCfg != nil {
		applyAgentFile(cfg, fileCfg)
	}
	if flagCfg != nil {
		applyAgentFlags(cfg, flagCfg, flagCfg.IsSet)
	}
	if envCfg != nil {
		applyAgentEnv(cfg, envCfg)
	}

	return cfg, nil
}

func loadAgentFile(flagCfg *flag.AgentConfigFlag, envCfg *env.AgentConfigEnv) (*file.AgentConfigFile, error) {
	var path string
	if flagCfg != nil {
		path = flagCfg.ConfigPath
	}
	if envCfg != nil && envCfg.Config != "" {
		path = envCfg.Config
	}
	if path == "" {
		return nil, nil
	}
	return file.LoadAgentConfig(path)
}

func applyAgentFlags(cfg *AgentConfig, f *flag.AgentConfigFlag, pick func(name string) bool) {
	if pick("a") {
		cfg.Address = f.Address
	}
	if pick("r") {
		cfg.ReportInterval = f.ReportInterval
	}
	if pick("p") {
		cfg.PollInterval = f.PollInterval
	}
	if pick("k") {
		cfg.Key = f.Key
	}
	if pick("l") {
		cfg.RateLimit = f.RateLimit
	}
	if pick("crypto-key") {
		cfg.CryptoKey = f.CryptoKey
	}
	if pick("grpc-address") {
		cfg.GRPCAddress = f.GRPCAddress
	}
}

func applyAgentFile(cfg *AgentConfig, f *file.AgentConfigFile) {
	setIf(&cfg.Address, f.Address)
	if f.ReportInterval != nil {
		cfg.ReportInterval = time.Duration(*f.ReportInterval)
	}
	if f.PollInterval != nil {
		cfg.PollInterval = time.Duration(*f.PollInterval)
	}
	setIf(&cfg.Key, f.Key)
	setIf(&cfg.RateLimit, f.RateLimit)
	setIf(&cfg.CryptoKey, f.CryptoKey)
	setIf(&cfg.GRPCAddress, f.GRPCAddress)
}

func applyAgentEnv(cfg *AgentConfig, envCfg *env.AgentConfigEnv) {
	if envCfg.Address != "" {
		cfg.Address = envCfg.Address
	}
	if envCfg.ReportInterval > 0 {
		cfg.ReportInterval = time.Duration(envCfg.ReportInterval) * time.Second
	} else if envCfg.ReportInterval < 0 {
		logger.Log.Info("REPORT_INTERVAL не применён: значение должно быть больше нуля",
			zap.Int("value", envCfg.ReportInterval))
	}
	if envCfg.PollInterval > 0 {
		cfg.PollInterval = time.Duration(envCfg.PollInterval) * time.Second
	} else if envCfg.PollInterval < 0 {
		logger.Log.Info("POLL_INTERVAL не применён: значение должно быть больше нуля",
			zap.Int("value", envCfg.PollInterval))
	}
	if envCfg.Key != "" {
		cfg.Key = envCfg.Key
	}
	if envCfg.RateLimit > 0 {
		cfg.RateLimit = envCfg.RateLimit
	} else if envCfg.RateLimit < 0 {
		logger.Log.Info("RATE_LIMIT не применён: значение должно быть больше нуля",
			zap.Int("value", envCfg.RateLimit))
	}
	if envCfg.CryptoKey != "" {
		cfg.CryptoKey = envCfg.CryptoKey
	}
	if envCfg.GRPCAddress != "" {
		cfg.GRPCAddress = envCfg.GRPCAddress
	}
}
