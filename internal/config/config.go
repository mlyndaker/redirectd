// Package config loads redirectd server configuration.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/cl0ckt0wer/redirectd/internal/telemetry"
	"gopkg.in/yaml.v3"
)

// Config is the top level server configuration.
type Config struct {
	// Addr is the listen address of the redirect server.
	Addr string `yaml:"addr"`
	// AdminAddr serves /healthz, /stats and /reload on a separate listener so
	// the redirect hot path needs no routing at all.
	AdminAddr string `yaml:"admin_addr"`
	// RulesFile is the path to the rule document.
	RulesFile string `yaml:"rules_file"`
	// TrustProxyHeaders makes the server derive the client IP from
	// X-Forwarded-For / X-Real-IP. Only enable behind a trusted proxy.
	TrustProxyHeaders bool `yaml:"trust_proxy_headers"`
	// NoMatchStatus is returned when no rule and no default action matched.
	NoMatchStatus int `yaml:"no_match_status"`

	ReadHeaderTimeout time.Duration `yaml:"read_header_timeout"`
	WriteTimeout      time.Duration `yaml:"write_timeout"`
	IdleTimeout       time.Duration `yaml:"idle_timeout"`
	ShutdownTimeout   time.Duration `yaml:"shutdown_timeout"`

	Geo        Geo                        `yaml:"geo"`
	ClickHouse telemetry.ClickHouseConfig `yaml:"clickhouse"`
	LogLevel   string                     `yaml:"log_level"`
}

// Geo configures geolocation resolution.
type Geo struct {
	// CityDB and ASNDB are paths to MaxMind GeoIP2/GeoLite2 databases.
	CityDB string `yaml:"city_db"`
	ASNDB  string `yaml:"asn_db"`
	// UseHeaders reads CDN geo headers before consulting the databases.
	UseHeaders bool `yaml:"use_headers"`
}

// Default returns the built-in configuration.
func Default() Config {
	return Config{
		Addr:              ":8080",
		AdminAddr:         "127.0.0.1:8081",
		RulesFile:         "rules.yaml",
		NoMatchStatus:     404,
		ReadHeaderTimeout: 2 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       75 * time.Second,
		ShutdownTimeout:   10 * time.Second,
		LogLevel:          "info",
		Geo:               Geo{UseHeaders: true},
		ClickHouse: telemetry.ClickHouseConfig{
			Table:         "redirect_events",
			Shards:        2,
			QueueSize:     65536,
			BatchSize:     8192,
			FlushInterval: time.Second,
			AutoMigrate:   true,
		},
	}
}

// Load reads a YAML configuration file (optional) and applies environment
// overrides. Environment variables win over the file.
func Load(path string) (Config, error) {
	cfg := Default()
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return cfg, fmt.Errorf("reading config %q: %w", path, err)
		}
		if err := yaml.Unmarshal(b, &cfg); err != nil {
			return cfg, fmt.Errorf("parsing config %q: %w", path, err)
		}
	}
	applyEnv(&cfg)
	if cfg.NoMatchStatus == 0 {
		cfg.NoMatchStatus = 404
	}
	return cfg, nil
}

func applyEnv(cfg *Config) {
	str := func(key string, dst *string) {
		if v, ok := os.LookupEnv(key); ok {
			*dst = v
		}
	}
	boolean := func(key string, dst *bool) {
		if v, ok := os.LookupEnv(key); ok {
			if b, err := strconv.ParseBool(v); err == nil {
				*dst = b
			}
		}
	}
	integer := func(key string, dst *int) {
		if v, ok := os.LookupEnv(key); ok {
			if n, err := strconv.Atoi(v); err == nil {
				*dst = n
			}
		}
	}
	str("REDIRECTD_ADDR", &cfg.Addr)
	str("REDIRECTD_ADMIN_ADDR", &cfg.AdminAddr)
	str("REDIRECTD_RULES", &cfg.RulesFile)
	str("REDIRECTD_LOG_LEVEL", &cfg.LogLevel)
	boolean("REDIRECTD_TRUST_PROXY_HEADERS", &cfg.TrustProxyHeaders)
	integer("REDIRECTD_NO_MATCH_STATUS", &cfg.NoMatchStatus)
	str("REDIRECTD_GEO_CITY_DB", &cfg.Geo.CityDB)
	str("REDIRECTD_GEO_ASN_DB", &cfg.Geo.ASNDB)
	boolean("REDIRECTD_GEO_USE_HEADERS", &cfg.Geo.UseHeaders)
	str("CLICKHOUSE_DSN", &cfg.ClickHouse.DSN)
	str("CLICKHOUSE_TABLE", &cfg.ClickHouse.Table)
	integer("CLICKHOUSE_SHARDS", &cfg.ClickHouse.Shards)
	integer("CLICKHOUSE_BATCH_SIZE", &cfg.ClickHouse.BatchSize)
	integer("CLICKHOUSE_QUEUE_SIZE", &cfg.ClickHouse.QueueSize)
	boolean("CLICKHOUSE_AUTO_MIGRATE", &cfg.ClickHouse.AutoMigrate)
	if v, ok := os.LookupEnv("CLICKHOUSE_FLUSH_INTERVAL"); ok {
		if d, err := time.ParseDuration(v); err == nil {
			cfg.ClickHouse.FlushInterval = d
		}
	}
}
