package flag

import "testing"

func TestParseServerFlags_ConfigPath(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "short", args: []string{"-c=server.json"}, want: "server.json"},
		{name: "long", args: []string{"-config", "server.json"}, want: "server.json"},
		{name: "long then short", args: []string{"-config=a.json", "-c=b.json"}, want: "b.json"},
		{name: "short then long", args: []string{"-c=a.json", "-config=b.json"}, want: "b.json"},
		{name: "absent", args: nil, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := ParseServerFlags(tt.args)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.ConfigPath != tt.want {
				t.Errorf("ConfigPath = %q, want %q", cfg.ConfigPath, tt.want)
			}
		})
	}
}

func TestParseAgentFlags_ConfigPath(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "short", args: []string{"-c", "agent.json"}, want: "agent.json"},
		{name: "long", args: []string{"-config=agent.json"}, want: "agent.json"},
		{name: "both", args: []string{"-c=a.json", "-config=b.json"}, want: "b.json"},
		{name: "absent", args: nil, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := ParseAgentFlags(tt.args)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.ConfigPath != tt.want {
				t.Errorf("ConfigPath = %q, want %q", cfg.ConfigPath, tt.want)
			}
		})
	}
}

func TestParseServerFlags_IsSet(t *testing.T) {
	cfg, err := ParseServerFlags([]string{"-a=localhost:9999", "-r=false", "-i=300"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, name := range []string{"a", "r", "i"} {
		if !cfg.IsSet(name) {
			t.Errorf("IsSet(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"f", "d", "k", "audit-file", "audit-url", "crypto-key", "c", "config"} {
		if cfg.IsSet(name) {
			t.Errorf("IsSet(%q) = true, want false", name)
		}
	}
}

func TestParseAgentFlags_IsSet(t *testing.T) {
	cfg, err := ParseAgentFlags([]string{"-p=2", "-k=secret"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.IsSet("p") || !cfg.IsSet("k") {
		t.Errorf("IsSet(p) = %v, IsSet(k) = %v, want true", cfg.IsSet("p"), cfg.IsSet("k"))
	}
	for _, name := range []string{"a", "r", "l", "crypto-key", "c", "config"} {
		if cfg.IsSet(name) {
			t.Errorf("IsSet(%q) = true, want false", name)
		}
	}
}
