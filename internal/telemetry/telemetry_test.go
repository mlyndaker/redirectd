package telemetry

import (
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestDiscardSink(t *testing.T) {
	var s Sink = Discard{}
	s.Record(&Event{})
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestColumnsAppendAndReset(t *testing.T) {
	cols := newColumns(4)
	if cols.rows() != 0 {
		t.Fatalf("rows = %d", cols.rows())
	}
	cols.append(&Event{
		Timestamp:      time.Unix(1700000000, 0),
		Method:         "GET",
		Host:           "example.com",
		ClientIP:       netip.MustParseAddr("198.51.100.7"),
		RulesEvaluated: 3,
		MatchedRule:    "eu",
		MatchedIndex:   1,
		Status:         302,
		DurationNS:     4200,
	})
	if cols.rows() != 1 {
		t.Fatalf("rows = %d", cols.rows())
	}
	if cols.clientIP[0].String() != "198.51.100.7" {
		t.Fatalf("client ip = %s", cols.clientIP[0])
	}

	// An unresolvable client address must not produce an invalid IPv6 value.
	cols.append(&Event{})
	if !cols.clientIP[1].IsValid() {
		t.Fatal("invalid address was not normalized")
	}

	cols.reset()
	if cols.rows() != 0 || len(cols.location) != 0 || cap(cols.ts) == 0 {
		t.Fatalf("reset did not clear rows while keeping capacity: rows=%d cap=%d", cols.rows(), cap(cols.ts))
	}
}

func TestConfigDefaults(t *testing.T) {
	cfg := ClickHouseConfig{}
	cfg.withDefaults()
	if cfg.Table == "" || cfg.Shards <= 0 || cfg.QueueSize <= 0 || cfg.BatchSize <= 0 || cfg.FlushInterval <= 0 {
		t.Fatalf("defaults not applied: %+v", cfg)
	}
}

func TestSchemaDDLUsesTableName(t *testing.T) {
	ddl := SchemaDDL("analytics.redirects")
	if !strings.Contains(ddl, "CREATE TABLE IF NOT EXISTS analytics.redirects") {
		t.Fatalf("unexpected DDL: %s", ddl)
	}
	for _, col := range []string{"rules_evaluated", "matched_rule", "matched_index", "duration_ns", "client_ip"} {
		if !strings.Contains(ddl, col) {
			t.Fatalf("DDL is missing column %q", col)
		}
	}
}
