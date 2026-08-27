// Command redirectd is an expr-lang driven HTTP redirect service with
// geolocation aware rules and ClickHouse telemetry.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cl0ckt0wer/redirectd/internal/config"
	"github.com/cl0ckt0wer/redirectd/internal/geo"
	"github.com/cl0ckt0wer/redirectd/internal/rules"
	"github.com/cl0ckt0wer/redirectd/internal/server"
	"github.com/cl0ckt0wer/redirectd/internal/telemetry"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "redirectd:", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", "", "path to the YAML configuration file")
	rulesPath := flag.String("rules", "", "path to the rule document (overrides config)")
	check := flag.Bool("check", false, "compile the rules, report the result and exit")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if *rulesPath != "" {
		cfg.RulesFile = *rulesPath
	}
	log := newLogger(cfg.LogLevel)

	set, err := rules.LoadFile(cfg.RulesFile)
	if err != nil {
		return err
	}
	if *check {
		fmt.Printf("ok: %d rules compiled (geo required: %t)\n", set.Len(), set.NeedsGeo)
		return nil
	}

	resolver, closeGeo, err := buildResolver(cfg, set, log)
	if err != nil {
		return err
	}
	defer closeGeo()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sink, err := buildSink(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer sink.Close()

	srv := server.New(cfg, set, resolver, sink, log)

	redirect := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
	}
	admin := &http.Server{
		Addr:              cfg.AdminAddr,
		Handler:           srv.AdminHandler(),
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
	}

	errCh := make(chan error, 2)
	go serve(redirect, errCh)
	if cfg.AdminAddr != "" {
		go serve(admin, errCh)
	}
	go watchSIGHUP(ctx, srv, log)

	log.Info("redirectd started",
		"addr", cfg.Addr,
		"admin_addr", cfg.AdminAddr,
		"rules", set.Len(),
		"geo_required", set.NeedsGeo,
		"clickhouse", cfg.ClickHouse.DSN != "",
	)

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	_ = admin.Shutdown(shutdownCtx)
	if err := redirect.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutting down: %w", err)
	}
	log.Info("redirectd stopped")
	return nil
}

func serve(s *http.Server, errCh chan<- error) {
	if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		errCh <- fmt.Errorf("listening on %s: %w", s.Addr, err)
	}
}

// watchSIGHUP recompiles the rule file on SIGHUP.
func watchSIGHUP(ctx context.Context, srv *server.Server, log *slog.Logger) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGHUP)
	defer signal.Stop(ch)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ch:
			set, err := srv.Reload()
			if err != nil {
				log.Error("rule reload failed", "error", err)
				continue
			}
			log.Info("rules reloaded", "rules", set.Len(), "geo_required", set.NeedsGeo)
		}
	}
}

// buildResolver wires the geolocation sources. When no compiled rule reads
// `geo`, resolution is skipped entirely and the databases are never opened.
func buildResolver(cfg config.Config, set *rules.Set, log *slog.Logger) (geo.Resolver, func(), error) {
	noop := func() {}
	if !set.NeedsGeo {
		log.Info("no rule references geo, skipping geolocation setup")
		return geo.Noop{}, noop, nil
	}
	var chain geo.Chain
	if cfg.Geo.UseHeaders {
		chain = append(chain, geo.Headers{})
	}
	if cfg.Geo.CityDB == "" && cfg.Geo.ASNDB == "" {
		if len(chain) == 0 {
			return nil, noop, errors.New("rules reference geo but no geo source is configured")
		}
		return chain, noop, nil
	}
	db, err := geo.OpenMMDB(cfg.Geo.CityDB, cfg.Geo.ASNDB)
	if err != nil {
		return nil, noop, err
	}
	chain = append(chain, db)
	return chain, func() { _ = db.Close() }, nil
}

func buildSink(ctx context.Context, cfg config.Config, log *slog.Logger) (telemetry.Sink, error) {
	if cfg.ClickHouse.DSN == "" {
		log.Warn("clickhouse dsn not configured, telemetry disabled")
		return telemetry.Discard{}, nil
	}
	connectCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return telemetry.NewClickHouse(connectCtx, cfg.ClickHouse, log)
}

func newLogger(level string) *slog.Logger {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(level)); err != nil {
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl}))
}
