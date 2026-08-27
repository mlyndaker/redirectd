package rules

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func mustCompile(t *testing.T, f *File) *Set {
	t.Helper()
	set, err := Compile(f)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	return set
}

func newEnv(t *testing.T, target string, headers map[string]string) *Env {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	env := NewEnv()
	env.Reset(r, netip.MustParseAddr("203.0.113.7"), time.Date(2026, 1, 2, 15, 4, 0, 0, time.UTC))
	return env
}

func TestEvalFirstMatchWins(t *testing.T) {
	set := mustCompile(t, &File{Rules: []Spec{
		{ID: "no", When: `path == "/other"`, Action: ActionSpec{Location: "https://a.example"}},
		{ID: "yes", When: `has_prefix("/shop")`, Action: ActionSpec{Status: 301, Location: "https://b.example"}},
		{ID: "never", When: `true`, Action: ActionSpec{Location: "https://c.example"}},
	}})

	m, err := set.Eval(newEnv(t, "http://example.com/shop/socks", nil))
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	if m.RuleID() != "yes" {
		t.Fatalf("matched %q, want %q", m.RuleID(), "yes")
	}
	if m.Evaluated != 2 {
		t.Fatalf("evaluated %d rules, want 2", m.Evaluated)
	}
	if m.Status != 301 || m.Location != "https://b.example" {
		t.Fatalf("got %d %q", m.Status, m.Location)
	}
}

func TestEvalFallback(t *testing.T) {
	set := mustCompile(t, &File{
		Rules:   []Spec{{ID: "a", When: `path == "/x"`, Action: ActionSpec{Location: "https://a.example"}}},
		Default: &ActionSpec{Status: 307, Location: "https://default.example"},
	})

	m, err := set.Eval(newEnv(t, "http://example.com/y", nil))
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	if !m.Fallback || m.RuleID() != "default" || m.Status != 307 {
		t.Fatalf("unexpected fallback match: %+v", m)
	}
	if m.Evaluated != 1 {
		t.Fatalf("evaluated %d rules, want 1", m.Evaluated)
	}
}

func TestNoMatch(t *testing.T) {
	set := mustCompile(t, &File{Rules: []Spec{
		{ID: "a", When: `path == "/x"`, Action: ActionSpec{Location: "https://a.example"}},
	}})
	m, err := set.Eval(newEnv(t, "http://example.com/y", nil))
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	if m.Matched() || m.RuleID() != "" {
		t.Fatalf("unexpected match: %+v", m)
	}
}

func TestDynamicLocationAndPreserveQuery(t *testing.T) {
	set := mustCompile(t, &File{Rules: []Spec{{
		ID:   "dyn",
		When: `true`,
		Action: ActionSpec{
			LocationExpr:  `"https://eu.example.com" + path`,
			PreserveQuery: true,
		},
	}}})

	m, err := set.Eval(newEnv(t, "http://example.com/shop?a=1&b=2", nil))
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	if want := "https://eu.example.com/shop?a=1&b=2"; m.Location != want {
		t.Fatalf("location = %q, want %q", m.Location, want)
	}
}

func TestPreserveQueryAppendsToExistingQuery(t *testing.T) {
	set := mustCompile(t, &File{Rules: []Spec{{
		ID:     "dyn",
		When:   `true`,
		Action: ActionSpec{Location: "https://x.example/?ref=1", PreserveQuery: true},
	}}})
	m, err := set.Eval(newEnv(t, "http://example.com/p?a=1", nil))
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	if want := "https://x.example/?ref=1&a=1"; m.Location != want {
		t.Fatalf("location = %q, want %q", m.Location, want)
	}
}

func TestGeoDetection(t *testing.T) {
	geoSet := mustCompile(t, &File{Rules: []Spec{
		{ID: "plain", When: `path == "/"`, Action: ActionSpec{Location: "https://a.example"}},
		{ID: "geo", When: `geo.country == "DE"`, Action: ActionSpec{Location: "https://de.example"}},
	}})
	if !geoSet.NeedsGeo {
		t.Fatal("set with a geo rule should require geo")
	}
	if geoSet.Rules()[0].NeedsGeo {
		t.Fatal("non-geo rule flagged as needing geo")
	}

	plain := mustCompile(t, &File{Rules: []Spec{
		{ID: "plain", When: `path == "/"`, Action: ActionSpec{Location: "https://a.example"}},
	}})
	if plain.NeedsGeo {
		t.Fatal("geo-free set should not require geo")
	}

	viaLocation := mustCompile(t, &File{Rules: []Spec{{
		ID:     "loc",
		When:   `true`,
		Action: ActionSpec{LocationExpr: `"https://" + lower(geo.country) + ".example.com"`},
	}}})
	if !viaLocation.NeedsGeo {
		t.Fatal("geo reference in location_expr should require geo")
	}
}

func TestGeoRuleEvaluation(t *testing.T) {
	set := mustCompile(t, &File{Rules: []Spec{{
		ID:     "eu",
		When:   `geo.in_eu and geo.country != "GB"`,
		Action: ActionSpec{LocationExpr: `"https://" + lower(geo.country) + ".example.com" + path`},
	}}})

	env := newEnv(t, "http://example.com/shop", nil)
	env.SetGeo(Geo{Country: "DE", InEU: true})
	m, err := set.Eval(env)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	if want := "https://de.example.com/shop"; m.Location != want {
		t.Fatalf("location = %q, want %q", m.Location, want)
	}

	env = newEnv(t, "http://example.com/shop", nil)
	env.SetGeo(Geo{Country: "GB", InEU: false})
	if m, _ := set.Eval(env); m.Matched() {
		t.Fatalf("GB request should not match, got %+v", m)
	}
}

func TestHostIndexSkipsForeignRules(t *testing.T) {
	set := mustCompile(t, &File{Rules: []Spec{
		{ID: "legacy", Hosts: []string{"legacy.example.com"}, When: `true`, Action: ActionSpec{Location: "https://new.example.com"}},
		{ID: "wild", Hosts: []string{"*.wild.example.com"}, When: `true`, Action: ActionSpec{Location: "https://wild.example.com"}},
		{ID: "global", When: `has_prefix("/g")`, Action: ActionSpec{Location: "https://g.example.com"}},
	}})

	m, err := set.Eval(newEnv(t, "http://legacy.example.com:8080/anything", nil))
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	if m.RuleID() != "legacy" || m.Evaluated != 1 {
		t.Fatalf("got rule %q after %d evaluations", m.RuleID(), m.Evaluated)
	}

	m, err = set.Eval(newEnv(t, "http://a.wild.example.com/g", nil))
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	if m.RuleID() != "wild" {
		t.Fatalf("wildcard host rule did not match, got %q", m.RuleID())
	}

	// A host with no host-scoped rules only sees the global rules.
	m, err = set.Eval(newEnv(t, "http://other.example.com/g", nil))
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	if m.RuleID() != "global" || m.Evaluated != 1 {
		t.Fatalf("got rule %q after %d evaluations", m.RuleID(), m.Evaluated)
	}
}

func TestHelpers(t *testing.T) {
	env := newEnv(t, "http://example.com/p?utm=spring%20sale&x=1", map[string]string{
		"X-Test": "yes",
		"Cookie": "campaign=autumn",
	})
	if got := env.param("utm"); got != "spring sale" {
		t.Fatalf("Param = %q", got)
	}
	if got := env.param("missing"); got != "" {
		t.Fatalf("Param(missing) = %q", got)
	}
	if got := env.header("X-Test"); got != "yes" {
		t.Fatalf("Header = %q", got)
	}
	if got := env.cookie("campaign"); got != "autumn" {
		t.Fatalf("Cookie = %q", got)
	}
	if !env.hasPrefix("/p") {
		t.Fatal("HasPrefix failed")
	}
	if env.Hour != 15 || env.Minute != 4 || env.Weekday != int(time.Friday) {
		t.Fatalf("clock helpers wrong: %d %d %d", env.Hour, env.Minute, env.Weekday)
	}
}

func TestBucketIsStableAndBounded(t *testing.T) {
	a := bucket(netip.MustParseAddr("198.51.100.10"))
	b := bucket(netip.MustParseAddr("198.51.100.10"))
	if a != b {
		t.Fatalf("bucket not stable: %d != %d", a, b)
	}
	for _, ip := range []string{"1.2.3.4", "8.8.8.8", "2001:db8::1", "203.0.113.9"} {
		if v := bucket(netip.MustParseAddr(ip)); v < 0 || v > 99 {
			t.Fatalf("bucket(%s) = %d out of range", ip, v)
		}
	}
	if v := bucket(netip.Addr{}); v != 0 {
		t.Fatalf("bucket(invalid) = %d", v)
	}
}

func TestCompileErrors(t *testing.T) {
	cases := map[string]File{
		"missing when":   {Rules: []Spec{{ID: "a", Action: ActionSpec{Location: "https://a"}}}},
		"bad syntax":     {Rules: []Spec{{ID: "a", When: `path ==`, Action: ActionSpec{Location: "https://a"}}}},
		"unknown field":  {Rules: []Spec{{ID: "a", When: `nope == 1`, Action: ActionSpec{Location: "https://a"}}}},
		"non-bool when":  {Rules: []Spec{{ID: "a", When: `path`, Action: ActionSpec{Location: "https://a"}}}},
		"no location":    {Rules: []Spec{{ID: "a", When: `true`}}},
		"both location":  {Rules: []Spec{{ID: "a", When: `true`, Action: ActionSpec{Location: "https://a", LocationExpr: `"https://a"`}}}},
		"bad status":     {Rules: []Spec{{ID: "a", When: `true`, Action: ActionSpec{Status: 200, Location: "https://a"}}}},
		"non-string loc": {Rules: []Spec{{ID: "a", When: `true`, Action: ActionSpec{LocationExpr: `1 + 1`}}}},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Compile(&f); err == nil {
				t.Fatal("expected a compile error")
			}
		})
	}
}

func TestDefaultStatusIs302(t *testing.T) {
	set := mustCompile(t, &File{Rules: []Spec{{ID: "a", When: `true`, Action: ActionSpec{Location: "https://a"}}}})
	m, _ := set.Eval(newEnv(t, "http://example.com/", nil))
	if m.Status != 302 {
		t.Fatalf("status = %d, want 302", m.Status)
	}
}
