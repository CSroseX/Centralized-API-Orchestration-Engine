package config

import (
	"strings"
	"testing"
)

func load(env map[string]string) (Config, error) {
	return Load(func(name string) string { return env[name] })
}

func TestDemoModeNeedsNothingElse(t *testing.T) {
	cfg, err := load(map[string]string{"DEMO_MODE": "true"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "8080" || cfg.Redis.Addr != "localhost:6379" || cfg.RatePerMinute != 100 || cfg.RateBurst != 100 || !cfg.DemoMode || cfg.UserServiceURL.Host != DemoUserAddr {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
}

func TestRedisURLForms(t *testing.T) {
	for value, wantTLS := range map[string]bool{
		"cache:6380":                   false,
		"redis://cache:6380":           false,
		"rediss://u:hidden@cache:6380": true,
	} {
		cfg, err := load(map[string]string{"REDIS_URL": value, "DEMO_MODE": "true"})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Redis.Addr != "cache:6380" || (cfg.Redis.TLSConfig != nil) != wantTLS {
			t.Errorf("%s: address %s, TLS %v", value, cfg.Redis.Addr, cfg.Redis.TLSConfig != nil)
		}
	}
}

func TestOutsideDemoModeBackendsAndTenantsAreRequired(t *testing.T) {
	_, err := load(nil)
	for _, name := range []string{"USER_SERVICE_URL", "ORDER_SERVICE_URL", "TENANTS_FILE"} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s not reported in: %v", name, err)
		}
	}
}

func TestBadSettingsAreAllReportedWithoutValues(t *testing.T) {
	env := map[string]string{
		"PORT":                  "hidden",
		"REDIS_URL":             "rediss://user:hidden@cache:notaport",
		"USER_SERVICE_URL":      "http://bad hidden",
		"ORDER_SERVICE_URL":     "hidden:9002",
		"DEMO_MODE":             "hidden",
		"REDIS_TIMEOUT":         "hidden",
		"UPSTREAM_TIMEOUT":      "hidden",
		"MAX_BODY_BYTES":        "hidden",
		"RATE_LIMIT_PER_MINUTE": "hidden",
		"RATE_LIMIT_BURST":      "0",
	}
	_, err := load(env)
	if err == nil {
		t.Fatal("expected an error")
	}
	for name := range env {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("%s not reported", name)
		}
	}
	if strings.Contains(err.Error(), "hidden") {
		t.Errorf("error repeats a value: %v", err)
	}
}
