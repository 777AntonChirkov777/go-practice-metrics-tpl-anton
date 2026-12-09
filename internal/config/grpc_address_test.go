package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type grpcAddressCase struct {
	name     string
	file     string
	args     []string
	env      *string
	want     string
	wantFail bool
}

var grpcAddressCases = []grpcAddressCase{
	{name: "not configured", want: ""},
	{name: "flag", args: []string{"-grpc-address=localhost:3200"}, want: "localhost:3200"},
	{name: "env only", env: ptr("localhost:3300"), want: "localhost:3300"},
	{name: "env overrides flag", args: []string{"-grpc-address=localhost:3200"}, env: ptr("localhost:3300"), want: "localhost:3300"},
	{name: "empty env keeps flag", args: []string{"-grpc-address=localhost:3200"}, env: ptr(""), want: "localhost:3200"},
	{name: "file only", file: `{"grpc_address": "localhost:3200"}`, want: "localhost:3200"},
	{name: "empty env keeps file", file: `{"grpc_address": "localhost:3200"}`, env: ptr(""), want: "localhost:3200"},
	{name: "explicit flag overrides file", file: `{"grpc_address": "localhost:3200"}`, args: []string{"-grpc-address=localhost:3400"}, want: "localhost:3400"},
	{name: "explicit empty flag disables", file: `{"grpc_address": "localhost:3200"}`, args: []string{"-grpc-address="}, want: ""},
	{name: "empty string in file disables", file: `{"grpc_address": ""}`, want: ""},
	{name: "env overrides flag and file", file: `{"grpc_address": "localhost:3200"}`, args: []string{"-grpc-address=localhost:3400"}, env: ptr("localhost:3500"), want: "localhost:3500"},
	{name: "number in file is fatal", file: `{"grpc_address": 3200}`, wantFail: true},
}

func (tc grpcAddressCase) argsWithFile(t *testing.T) ([]string, string) {
	t.Helper()
	if tc.file == "" {
		return tc.args, ""
	}
	path := writeConfigFile(t, tc.file)
	return append([]string{"-c=" + path}, tc.args...), path
}

func TestGetServerConfig_GRPCAddress(t *testing.T) {
	for _, tc := range grpcAddressCases {
		t.Run(tc.name, func(t *testing.T) {
			resetServerEnv(t)
			if tc.env != nil {
				t.Setenv("GRPC_ADDRESS", *tc.env)
			}
			args, path := tc.argsWithFile(t)

			cfg, err := GetServerConfig(args)
			if tc.wantFail {
				require.Error(t, err)
				assert.Contains(t, err.Error(), path)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.GRPCAddress)
		})
	}
}

func TestGetAgentConfig_GRPCAddress(t *testing.T) {
	for _, tc := range grpcAddressCases {
		t.Run(tc.name, func(t *testing.T) {
			clearAgentEnv(t)
			if tc.env != nil {
				t.Setenv("GRPC_ADDRESS", *tc.env)
			}
			args, path := tc.argsWithFile(t)

			cfg, err := GetAgentConfig(args)
			if tc.wantFail {
				require.Error(t, err)
				assert.Nil(t, cfg)
				assert.Contains(t, err.Error(), path)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.GRPCAddress)
		})
	}
}
