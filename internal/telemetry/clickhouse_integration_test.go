package telemetry

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
)

// TestClickHouseRoundTrip exercises the real insert path. It runs only when
// CLICKHOUSE_DSN points at a reachable server:
//
//	docker compose -f deploy/docker-compose.yml up -d clickhouse
//	CLICKHOUSE_DSN=clickhouse://default@127.0.0.1:9000/default go test ./...
func TestClickHouseRoundTrip(t *testing.T) {
	dsn := os.Getenv("CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("CLICKHOUSE_DSN is not set")
	}
	ctx := context.Background()
	table := fmt.Sprintf("redirect_events_test_%d", time.Now().UnixNano())

	cfg := ClickHouseConfig{
		DSN:           dsn,
		Table:         table,
		Shards:        2,
		QueueSize:     1024,
		BatchSize:     256,
		FlushInterval: 100 * time.Millisecond,
		AutoMigrate:   true,
	}
	sink, err := NewClickHouse(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewClickHouse: %v", err)
	}

	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = conn.Exec(ctx, "DROP TABLE IF EXISTS "+table)
		_ = conn.Close()
	})

	const n = 1000
	now := time.Now().UTC().Truncate(time.Millisecond)
	for i := range n {
		sink.Record(&Event{
			Timestamp:      now,
			Method:         "GET",
			Host:           "shop.example.com",
			Path:           fmt.Sprintf("/shop/%d", i),
			Query:          "utm=spring",
			UserAgent:      "redirectd-test",
			Referer:        "https://ref.example",
			ClientIP:       netip.MustParseAddr("198.51.100.7"),
			Country:        "DE",
			Region:         "BE",
			City:           "Berlin",
			ASN:            3320,
			RulesEvaluated: uint16(i%7 + 1),
			MatchedRule:    "eu-storefront",
			MatchedIndex:   2,
			Status:         302,
			Location:       "https://eu.example.com/shop",
			DurationNS:     uint32(1000 + i),
		})
	}
	if err := sink.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	stats := sink.Stats()
	if stats.Inserted != n || stats.Dropped != 0 || stats.Failures != 0 {
		t.Fatalf("unexpected sink stats: %+v", stats)
	}

	var count uint64
	if err := conn.QueryRow(ctx, "SELECT count() FROM "+table).Scan(&count); err != nil {
		t.Fatalf("count query: %v", err)
	}
	if count != n {
		t.Fatalf("rows in clickhouse = %d, want %d", count, n)
	}

	var (
		host      string
		path      string
		ip        netip.Addr
		country   string
		evaluated uint16
		rule      string
		index     int32
		status    uint16
		duration  uint32
		ts        time.Time
	)
	err = conn.QueryRow(ctx, `
		SELECT host, path, client_ip, country, rules_evaluated, matched_rule, matched_index, status, duration_ns, ts
		FROM `+table+` WHERE path = '/shop/42'`).
		Scan(&host, &path, &ip, &country, &evaluated, &rule, &index, &status, &duration, &ts)
	if err != nil {
		t.Fatalf("row query: %v", err)
	}
	switch {
	case host != "shop.example.com" || path != "/shop/42":
		t.Fatalf("request columns wrong: %s %s", host, path)
	case ip.Unmap().String() != "198.51.100.7":
		t.Fatalf("client_ip = %s", ip)
	case country != "DE":
		t.Fatalf("country = %s", country)
	case evaluated != uint16(42%7+1):
		t.Fatalf("rules_evaluated = %d", evaluated)
	case rule != "eu-storefront" || index != 2:
		t.Fatalf("matched rule columns wrong: %s %d", rule, index)
	case status != 302:
		t.Fatalf("status = %d", status)
	case duration != 1042:
		t.Fatalf("duration_ns = %d", duration)
	case !ts.Equal(now):
		t.Fatalf("ts = %s, want %s", ts, now)
	}
}

// TestClickHouseDropsWhenSaturated verifies the sink never blocks the redirect
// path: with a one-slot queue and a stalled writer, excess events are counted
// as dropped instead of applying backpressure.
func TestClickHouseDropsWhenSaturated(t *testing.T) {
	dsn := os.Getenv("CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("CLICKHOUSE_DSN is not set")
	}
	ctx := context.Background()
	table := fmt.Sprintf("redirect_events_drop_%d", time.Now().UnixNano())
	sink, err := NewClickHouse(ctx, ClickHouseConfig{
		DSN:           dsn,
		Table:         table,
		Shards:        1,
		QueueSize:     1,
		BatchSize:     1 << 20,
		FlushInterval: time.Hour,
		AutoMigrate:   true,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewClickHouse: %v", err)
	}
	t.Cleanup(func() {
		_ = sink.Close()
		opts, _ := clickhouse.ParseDSN(dsn)
		if conn, err := clickhouse.Open(opts); err == nil {
			_ = conn.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_ = conn.Close()
		}
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 10000 {
			sink.Record(&Event{Timestamp: time.Now()})
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Record blocked when the queue was saturated")
	}
	if sink.Stats().Dropped == 0 {
		t.Fatal("expected dropped events on a saturated queue")
	}
}
