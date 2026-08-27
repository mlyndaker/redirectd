// Package rules implements the expr-lang backed redirect rule engine.
package rules

import (
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// Geo carries the geolocation attributes exposed to rule expressions as `geo`.
// It is resolved at most once per request and only when at least one compiled
// rule references `geo`.
type Geo struct {
	Country     string  `expr:"country"`
	Continent   string  `expr:"continent"`
	Region      string  `expr:"region"`
	City        string  `expr:"city"`
	PostalCode  string  `expr:"postal_code"`
	TimeZone    string  `expr:"time_zone"`
	Latitude    float64 `expr:"latitude"`
	Longitude   float64 `expr:"longitude"`
	ASN         uint32  `expr:"asn"`
	Org         string  `expr:"org"`
	InEU        bool    `expr:"in_eu"`
	IsAnonymous bool    `expr:"is_anonymous"`
}

// Env is the evaluation environment handed to every compiled program.
//
// Two details matter for throughput. It is a struct rather than a map, so expr
// resolves every variable at compile time instead of hashing a name per access.
// And helpers are exposed as func-typed fields rather than methods, because a
// method call forces expr through reflect-based dispatch (~700ns) while a
// func(string) string field hits the VM's typed call fast path (~40ns). The
// closures are bound once per pooled Env, not per request.
type Env struct {
	Method string `expr:"method"`
	Scheme string `expr:"scheme"`
	Host   string `expr:"host"`
	Path   string `expr:"path"`
	Query  string `expr:"query"`
	IP     string `expr:"ip"`
	// Geo is a pointer so reading `geo.country` boxes 8 bytes instead of
	// copying the whole record onto the VM stack.
	Geo *Geo `expr:"geo"`

	// header, cookie, param and has_prefix are request helpers.
	HeaderFn    func(string) string `expr:"header"`
	CookieFn    func(string) string `expr:"cookie"`
	ParamFn     func(string) string `expr:"param"`
	HasPrefixFn func(string) bool   `expr:"has_prefix"`

	// Hour, Minute and Weekday are UTC wall-clock helpers for time windows.
	Hour    int `expr:"hour"`
	Minute  int `expr:"minute"`
	Weekday int `expr:"weekday"`

	// Bucket is a stable 0-99 hash of the client IP, for percentage rollouts.
	Bucket int `expr:"bucket"`

	geoData Geo
	req     *http.Request
	addr    netip.Addr
}

// NewEnv returns an environment with its helper closures bound. Environments
// are reused across requests through a pool; Reset rebinds them to a request.
func NewEnv() *Env {
	e := &Env{}
	e.bind()
	return e
}

func (e *Env) bind() {
	e.Geo = &e.geoData
	e.HeaderFn = e.header
	e.CookieFn = e.cookie
	e.ParamFn = e.param
	e.HasPrefixFn = e.hasPrefix
}

// Reset rebinds the environment to a request. Geo stays zeroed; the caller
// fills it via SetGeo only when the active rule set needs it.
func (e *Env) Reset(r *http.Request, addr netip.Addr, now time.Time) {
	if e.Geo == nil {
		e.bind()
	}
	e.req = r
	e.addr = addr
	e.Method = r.Method
	e.Host = r.Host
	e.Path = r.URL.Path
	e.Query = r.URL.RawQuery
	if r.TLS != nil {
		e.Scheme = "https"
	} else {
		e.Scheme = "http"
	}
	e.IP = addrString(addr)
	e.Hour, e.Minute, _ = now.Clock()
	e.Weekday = int(now.Weekday())
	e.Bucket = bucket(addr)
	e.geoData = Geo{}
}

// SetScheme overrides the scheme derived from the connection, for deployments
// that terminate TLS at a trusted proxy.
func (e *Env) SetScheme(scheme string) { e.Scheme = scheme }

// SetGeo attaches resolved geolocation data to the environment.
func (e *Env) SetGeo(g Geo) { e.geoData = g }

// GeoData returns the geolocation currently bound to the environment.
func (e *Env) GeoData() Geo { return e.geoData }

// Addr returns the parsed client address bound to this environment.
func (e *Env) Addr() netip.Addr { return e.addr }

// header returns the first value of an HTTP request header, or "".
func (e *Env) header(name string) string { return e.req.Header.Get(name) }

// cookie returns the value of a request cookie, or "".
func (e *Env) cookie(name string) string {
	c, err := e.req.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

// param returns a query string parameter without allocating the full value map
// for the common single-lookup case.
func (e *Env) param(name string) string {
	q := e.Query
	for q != "" {
		var kv string
		kv, q, _ = strings.Cut(q, "&")
		if kv == "" {
			continue
		}
		k, v, _ := strings.Cut(kv, "=")
		if k != name {
			continue
		}
		if !strings.ContainsAny(v, "%+") {
			return v
		}
		dec, err := queryUnescape(v)
		if err != nil {
			return ""
		}
		return dec
	}
	return ""
}

// hasPrefix reports whether the request path starts with prefix.
func (e *Env) hasPrefix(prefix string) bool { return strings.HasPrefix(e.Path, prefix) }
