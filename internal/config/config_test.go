package config

import "testing"

func TestApplyEnv_IntervalMsAlias(t *testing.T) {
	tests := []struct {
		name       string
		collectEnv string
		legacyEnv  string
		want       int
	}{
		{name: "新变量名生效", collectEnv: "900", legacyEnv: "", want: 900},
		{name: "旧变量名兼容", collectEnv: "", legacyEnv: "800", want: 800},
		{name: "新变量名优先", collectEnv: "700", legacyEnv: "800", want: 700},
		{name: "非法值保留默认", collectEnv: "bad", legacyEnv: "bad", want: 500},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("IYCMS_COLLECT_INTERVAL_MS", tt.collectEnv)
			t.Setenv("IYCMS_INTERVAL_MS", tt.legacyEnv)
			cfg := Default()
			cfg.applyEnv()
			if cfg.Collect.IntervalMs != tt.want {
				t.Fatalf("IntervalMs = %d, want %d", cfg.Collect.IntervalMs, tt.want)
			}
		})
	}
}
