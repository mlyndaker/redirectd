package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/cl0ckt0wer/redirectd/internal/config"
	"github.com/cl0ckt0wer/redirectd/internal/geo"
	"github.com/cl0ckt0wer/redirectd/internal/rules"
	"github.com/cl0ckt0wer/redirectd/internal/telemetry"
)

type fakeSink struct {
	mu     sync.Mutex
	events []telemetry.Event
}

func (f *fakeSink) Record(e *telemetry.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, *e)
}

func (f *fakeSink) Close() error { return nil }

func (f *fakeSink) last() telemetry.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.events[len(f.events)-1]
}

type staticGeo rules.Geo

func (g staticGeo) Resolve(_ *http.Request, _ netip.Addr, out *rules.Geo) { *out = rules.Geo(g) }

func newTestServer(t *testing.T, f *rules.File, resolver geo.Resolver) (*Server, *fakeSink) {
	t.Helper()
	set, err := rules.Compile(f)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	sink := &fakeSink{}
	cfg := config.Default()
	cfg.TrustProxyHeaders = true
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(cfg, set, resolver, sink, log), sink
}

func TestServeRedirect(t *testing.T) {
	srv, sink := newTestServer(t, &rules.File{Rules: []rules.Spec{
		{ID: "skip", When: `path == "/nope"`, Action: rules.ActionSpec{Location: "https://nope.example"}},
		{
			ID:   "eu",
			When: `geo.country == "DE"`,
			Action: rules.ActionSpec{
				Status:        301,
				LocationExpr:  `"https://eu.example.com" + path`,
				PreserveQuery: true,
				Headers:       map[string]string{"Cache-Control": "private"},
			},
		},
	}}, staticGeo{Country: "DE", Region: "BE", City: "Berlin", ASN: 3320, InEU: true})

	r := httptest.NewRequest(http.MethodGet, "http://shop.example.com/shop?a=1", nil)
	r.Header.Set("X-Forwarded-For", "198.51.100.23, 10.0.0.1")
	r.Header.Set("User-Agent", "test-agent")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)

	if w.Code != 301 {
		t.Fatalf("status = %d, want 301", w.Code)
	}
	if got := w.Header().Get("Location"); got != "https://eu.example.com/shop?a=1" {
		t.Fatalf("location = %q", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "private" {
		t.Fatalf("cache-control = %q", got)
	}

	e := sink.last()
	switch {
	case e.MatchedRule != "eu":
		t.Fatalf("matched rule = %q", e.MatchedRule)
	case e.MatchedIndex != 1:
		t.Fatalf("matched index = %d", e.MatchedIndex)
	case e.RulesEvaluated != 2:
		t.Fatalf("rules evaluated = %d", e.RulesEvaluated)
	case e.Status != 301:
		t.Fatalf("event status = %d", e.Status)
	case e.Country != "DE" || e.Region != "BE" || e.City != "Berlin" || e.ASN != 3320:
		t.Fatalf("geo not recorded: %+v", e)
	case e.ClientIP.String() != "198.51.100.23":
		t.Fatalf("client ip = %s", e.ClientIP)
	case e.Host != "shop.example.com" || e.Path != "/shop" || e.Query != "a=1":
		t.Fatalf("request not recorded: %+v", e)
	case e.UserAgent != "test-agent":
		t.Fatalf("user agent = %q", e.UserAgent)
	case e.Location != "https://eu.example.com/shop?a=1":
		t.Fatalf("event location = %q", e.Location)
	case e.DurationNS == 0:
		t.Fatal("duration not recorded")
	}
}

func TestServeNoMatch(t *testing.T) {
	srv, sink := newTestServer(t, &rules.File{Rules: []rules.Spec{
		{ID: "a", When: `path == "/x"`, Action: rules.ActionSpec{Location: "https://a.example"}},
	}}, geo.Noop{})

	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.com/y", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	e := sink.last()
	if e.MatchedRule != "" || e.MatchedIndex != -1 || e.Status != 404 {
		t.Fatalf("unexpected event: %+v", e)
	}
	if e.RulesEvaluated != 1 {
		t.Fatalf("rules evaluated = %d", e.RulesEvaluated)
	}
}

func TestGeoSkippedWhenUnused(t *testing.T) {
	var resolved bool
	srv, _ := newTestServer(t, &rules.File{Rules: []rules.Spec{
		{ID: "a", When: `path == "/x"`, Action: rules.ActionSpec{Location: "https://a.example"}},
	}}, resolverFunc(func() { resolved = true }))

	srv.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://example.com/x", nil))
	if resolved {
		t.Fatal("geo resolved for a rule set that never reads geo")
	}
	if srv.Rules().NeedsGeo {
		t.Fatal("NeedsGeo should be false")
	}
}

type resolverFunc func()

func (f resolverFunc) Resolve(*http.Request, netip.Addr, *rules.Geo) { f() }

func TestPrefiltersSkipEvaluation(t *testing.T) {
	srv, sink := newTestServer(t, &rules.File{Rules: []rules.Spec{
		{ID: "api-only", Prefix: "/api", When: `true`, Action: rules.ActionSpec{Location: "https://api.example"}},
		{ID: "post-only", Methods: []string{"post"}, When: `true`, Action: rules.ActionSpec{Location: "https://post.example"}},
		{ID: "catch-all", When: `true`, Action: rules.ActionSpec{Location: "https://all.example"}},
	}}, geo.Noop{})

	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.com/web", nil))
	e := sink.last()
	if e.MatchedRule != "catch-all" {
		t.Fatalf("matched %q", e.MatchedRule)
	}
	if e.RulesEvaluated != 1 {
		t.Fatalf("rules evaluated = %d, want 1 (prefilters should skip two rules)", e.RulesEvaluated)
	}

	w = httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "http://example.com/api/v1", nil))
	if got := w.Header().Get("Location"); got != "https://api.example" {
		t.Fatalf("location = %q", got)
	}
}

func TestRemoteAddrFallback(t *testing.T) {
	srv, sink := newTestServer(t, &rules.File{Rules: []rules.Spec{
		{ID: "a", When: `ip == "192.0.2.1"`, Action: rules.ActionSpec{Location: "https://a.example"}},
	}}, geo.Noop{})

	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.com/", nil))
	if w.Code != 302 {
		t.Fatalf("status = %d, want 302 (httptest RemoteAddr is 192.0.2.1)", w.Code)
	}
	if got := sink.last().ClientIP.String(); got != "192.0.2.1" {
		t.Fatalf("client ip = %s", got)
	}
}

func TestAdminEndpoints(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rules.yaml")
	write := func(t *testing.T, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(t, "rules:\n  - id: one\n    when: 'true'\n    action:\n      location: https://one.example\n")

	set, err := rules.LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	cfg := config.Default()
	cfg.RulesFile = path
	srv := New(cfg, set, geo.Noop{}, telemetry.Discard{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	admin := srv.AdminHandler()

	do := func(method, target string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		admin.ServeHTTP(w, httptest.NewRequest(method, target, nil))
		return w
	}

	if w := do(http.MethodGet, "/healthz"); w.Code != 200 {
		t.Fatalf("healthz = %d", w.Code)
	}
	if w := do(http.MethodGet, "/stats"); w.Code != 200 {
		t.Fatalf("stats = %d", w.Code)
	}
	if w := do(http.MethodGet, "/rules"); w.Code != 200 {
		t.Fatalf("rules = %d", w.Code)
	}

	write(t, "rules:\n  - id: one\n    when: 'true'\n    action:\n      location: https://one.example\n  - id: two\n    when: 'false'\n    action:\n      location: https://two.example\n")
	if w := do(http.MethodPost, "/reload"); w.Code != 200 {
		t.Fatalf("reload = %d: %s", w.Code, w.Body.String())
	}
	if got := srv.Rules().Len(); got != 2 {
		t.Fatalf("rules after reload = %d, want 2", got)
	}

	write(t, "rules:\n  - id: broken\n    when: 'path ==='\n")
	if w := do(http.MethodPost, "/reload"); w.Code != 400 {
		t.Fatalf("reload of a broken file = %d, want 400", w.Code)
	}
	if got := srv.Rules().Len(); got != 2 {
		t.Fatalf("failed reload must keep the previous rule set, got %d rules", got)
	}
}

func BenchmarkServeHTTP(b *testing.B) {
	set, err := rules.Compile(&rules.File{Rules: []rules.Spec{
		{ID: "miss", When: `path == "/none"`, Action: rules.ActionSpec{Location: "https://miss.example"}},
		{ID: "eu", When: `geo.in_eu and path startsWith "/shop"`, Action: rules.ActionSpec{LocationExpr: `"https://eu.example.com" + path`}},
	}})
	if err != nil {
		b.Fatal(err)
	}
	srv := New(config.Default(), set, staticGeo{Country: "DE", InEU: true}, telemetry.Discard{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := httptest.NewRequest(http.MethodGet, "http://example.com/shop/socks", nil)

	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		w := httptest.NewRecorder()
		for pb.Next() {
			clear(w.Header())
			srv.ServeHTTP(w, r)
		}
	})
}

func TestForwardedProtoScheme(t *testing.T) {
	srv, _ := newTestServer(t, &rules.File{Rules: []rules.Spec{
		{ID: "force-https", When: `scheme != "https"`, Action: rules.ActionSpec{LocationExpr: `"https://" + host + path`}},
	}}, geo.Noop{})

	for _, tc := range []struct {
		proto string
		want  int
	}{
		{proto: "", want: http.StatusFound},
		{proto: "http", want: http.StatusFound},
		{proto: "https", want: http.StatusNotFound},
		{proto: "HTTPS, http", want: http.StatusNotFound},
	} {
		r := httptest.NewRequest(http.MethodGet, "http://www.example.com/a", nil)
		if tc.proto != "" {
			r.Header.Set("X-Forwarded-Proto", tc.proto)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("X-Forwarded-Proto %q: status = %d, want %d", tc.proto, w.Code, tc.want)
		}
	}
}
