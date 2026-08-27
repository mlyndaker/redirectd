package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != ":8080" || cfg.NoMatchStatus != 404 || cfg.ClickHouse.BatchSize != 8192 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadFileAndEnvOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := `
addr: ":9999"
rules_file: /etc/redirectd/rules.yaml
trust_proxy_headers: true
geo:
  city_db: /data/GeoLite2-City.mmdb
clickhouse:
  dsn: clickhouse://file@localhost:9000/file
  batch_size: 4096
  flush_interval: 250ms
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	switch {
	case cfg.Addr != ":9999":
		t.Fatalf("addr = %q", cfg.Addr)
	case !cfg.TrustProxyHeaders:
		t.Fatal("trust_proxy_headers not applied")
	case cfg.Geo.CityDB != "/data/GeoLite2-City.mmdb":
		t.Fatalf("city_db = %q", cfg.Geo.CityDB)
	case cfg.ClickHouse.BatchSize != 4096:
		t.Fatalf("batch_size = %d", cfg.ClickHouse.BatchSize)
	case cfg.ClickHouse.FlushInterval != 250*time.Millisecond:
		t.Fatalf("flush_interval = %s", cfg.ClickHouse.FlushInterval)
	case cfg.ClickHouse.Table != "redirect_events":
		t.Fatalf("table = %q, defaults should survive a partial file", cfg.ClickHouse.Table)
	}

	t.Setenv("CLICKHOUSE_DSN", "clickhouse://env@localhost:9000/env")
	t.Setenv("CLICKHOUSE_FLUSH_INTERVAL", "2s")
	t.Setenv("REDIRECTD_ADDR", ":7777")
	t.Setenv("REDIRECTD_NO_MATCH_STATUS", "204")
	t.Setenv("REDIRECTD_GEO_USE_HEADERS", "false")

	cfg, err = Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	switch {
	case cfg.Addr != ":7777":
		t.Fatalf("env override of addr failed: %q", cfg.Addr)
	case cfg.ClickHouse.DSN != "clickhouse://env@localhost:9000/env":
		t.Fatalf("env override of dsn failed: %q", cfg.ClickHouse.DSN)
	case cfg.ClickHouse.FlushInterval != 2*time.Second:
		t.Fatalf("flush_interval = %s", cfg.ClickHouse.FlushInterval)
	case cfg.NoMatchStatus != 204:
		t.Fatalf("no_match_status = %d", cfg.NoMatchStatus)
	case cfg.Geo.UseHeaders:
		t.Fatal("use_headers should be disabled by the environment")
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "absent.yaml")); err == nil {
		t.Fatal("expected an error for a missing config file")
	}
}

func TestLoadInvalidYAML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(path, []byte("addr: [1,2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected a parse error")
	}
}
