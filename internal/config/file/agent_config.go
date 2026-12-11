package file

import (
	"errors"
	"fmt"
	"time"
)

type AgentConfigFile struct {
	Address        *string   `json:"address"`
	ReportInterval *Duration `json:"report_interval"`
	PollInterval   *Duration `json:"poll_interval"`
	CryptoKey      *string   `json:"crypto_key"`
	Key            *string   `json:"key"`
	RateLimit      *int      `json:"rate_limit"`
	GRPCAddress    *string   `json:"grpc_address"`
}

func LoadAgentConfig(path string) (*AgentConfigFile, error) {
	cfg := &AgentConfigFile{}
	if err := load(path, cfg, cfg.validate); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *AgentConfigFile) validate() error {
	if c.Address != nil && *c.Address == "" {
		return errors.New("address не может быть пустым")
	}
	if c.ReportInterval != nil && *c.ReportInterval <= 0 {
		return fmt.Errorf("report_interval должен быть больше нуля: %s", time.Duration(*c.ReportInterval))
	}
	if c.PollInterval != nil && *c.PollInterval <= 0 {
		return fmt.Errorf("poll_interval должен быть больше нуля: %s", time.Duration(*c.PollInterval))
	}
	if c.RateLimit != nil && *c.RateLimit <= 0 {
		return fmt.Errorf("rate_limit должен быть больше нуля: %d", *c.RateLimit)
	}
	return nil
}
