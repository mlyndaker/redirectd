// Package server implements the redirect HTTP handler.
package server

import (
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cl0ckt0wer/redirectd/internal/config"
	"github.com/cl0ckt0wer/redirectd/internal/geo"
	"github.com/cl0ckt0wer/redirectd/internal/rules"
	"github.com/cl0ckt0wer/redirectd/internal/telemetry"
)

// Server evaluates redirect rules for incoming requests.
type Server struct {
	cfg  config.Config
	log  *slog.Logger
	geo  geo.Resolver
	sink telemetry.Sink

	set     atomic.Pointer[rules.Set]
	envPool sync.Pool

	requests  atomic.Uint64
	redirects atomic.Uint64
	errors    atomic.Uint64
	reloads   atomic.Uint64
}

// New returns a server serving set.
func New(cfg config.Config, set *rules.Set, resolver geo.Resolver, sink telemetry.Sink, log *slog.Logger) *Server {
	s := &Server{
		cfg:     cfg,
		log:     log,
		geo:     resolver,
		sink:    sink,
		envPool: sync.Pool{New: func() any { return rules.NewEnv() }},
	}
	s.set.Store(set)
	return s
}

// Rules returns the active rule set.
func (s *Server) Rules() *rules.Set { return s.set.Load() }

// Reload compiles the rule file and swaps it in atomically. In-flight requests
// keep using the previous snapshot; no locking happens on the hot path.
func (s *Server) Reload() (*rules.Set, error) {
	set, err := rules.LoadFile(s.cfg.RulesFile)
	if err != nil {
		return nil, err
	}
	s.set.Store(set)
	s.reloads.Add(1)
	return set, nil
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	s.requests.Add(1)

	set := s.set.Load()
	addr := s.clientAddr(r)

	env := s.envPool.Get().(*rules.Env)
	env.Reset(r, addr, start)
	if s.cfg.TrustProxyHeaders {
		if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
			first, _, _ := strings.Cut(proto, ",")
			env.SetScheme(strings.ToLower(strings.TrimSpace(first)))
		}
	}
	if set.NeedsGeo {
		var g rules.Geo
		s.geo.Resolve(r, addr, &g)
		env.SetGeo(g)
	}

	match, err := set.Eval(env)
	elapsed := time.Since(start)
	if err != nil {
		s.errors.Add(1)
		s.log.Error("rule evaluation failed", "error", err, "path", r.URL.Path)
	}

	status := s.cfg.NoMatchStatus
	if match.Matched() {
		status = match.Status
		h := w.Header()
		for _, kv := range match.Headers {
			h.Set(kv[0], kv[1])
		}
		h.Set("Location", match.Location)
		s.redirects.Add(1)
	}
	w.WriteHeader(status)

	s.record(r, env, &match, addr, start, elapsed, status)
	s.envPool.Put(env)
}

func (s *Server) record(r *http.Request, env *rules.Env, m *rules.Match, addr netip.Addr, start time.Time, elapsed time.Duration, status int) {
	e := telemetry.Event{
		Timestamp:      start,
		Method:         r.Method,
		Host:           env.Host,
		Path:           env.Path,
		Query:          env.Query,
		UserAgent:      r.Header.Get("User-Agent"),
		Referer:        r.Header.Get("Referer"),
		ClientIP:       addr,
		Country:        env.Geo.Country,
		Region:         env.Geo.Region,
		City:           env.Geo.City,
		ASN:            env.Geo.ASN,
		RulesEvaluated: uint16(m.Evaluated),
		MatchedRule:    m.RuleID(),
		MatchedIndex:   -1,
		Status:         uint16(status),
		Location:       m.Location,
		DurationNS:     uint32(elapsed.Nanoseconds()),
	}
	if m.Rule != nil {
		e.MatchedIndex = int32(m.Rule.Index)
	}
	s.sink.Record(&e)
}

// clientAddr extracts the client address, preferring proxy headers when the
// deployment declares them trustworthy.
func (s *Server) clientAddr(r *http.Request) netip.Addr {
	if s.cfg.TrustProxyHeaders {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first, _, _ := strings.Cut(xff, ",")
			if addr, ok := parseAddr(strings.TrimSpace(first)); ok {
				return addr
			}
		}
		if xr := r.Header.Get("X-Real-IP"); xr != "" {
			if addr, ok := parseAddr(strings.TrimSpace(xr)); ok {
				return addr
			}
		}
	}
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	addr, _ := parseAddr(host)
	return addr
}

func parseAddr(s string) (netip.Addr, bool) {
	if s == "" {
		return netip.Addr{}, false
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap(), true
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// Stats is a snapshot of server counters.
type Stats struct {
	Requests  uint64          `json:"requests"`
	Redirects uint64          `json:"redirects"`
	Errors    uint64          `json:"errors"`
	Reloads   uint64          `json:"reloads"`
	Rules     int             `json:"rules"`
	NeedsGeo  bool            `json:"needs_geo"`
	Telemetry telemetry.Stats `json:"telemetry"`
}

// Stats returns current server counters.
func (s *Server) Stats() Stats {
	set := s.set.Load()
	st := Stats{
		Requests:  s.requests.Load(),
		Redirects: s.redirects.Load(),
		Errors:    s.errors.Load(),
		Reloads:   s.reloads.Load(),
		Rules:     set.Len(),
		NeedsGeo:  set.NeedsGeo,
	}
	if ch, ok := s.sink.(*telemetry.ClickHouse); ok {
		st.Telemetry = ch.Stats()
	}
	return st
}
