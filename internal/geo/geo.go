// Package geo resolves the geolocation attributes exposed to redirect rules.
package geo

import (
	"fmt"
	"net/http"
	"net/netip"
	"sync"

	"github.com/cl0ckt0wer/redirectd/internal/rules"
	maxminddb "github.com/oschwald/maxminddb-golang/v2"
)

// Resolver fills out with the geolocation of a request. Implementations must
// be safe for concurrent use and must not allocate on the happy path where
// avoidable, since Resolve runs on every request that needs geo data.
type Resolver interface {
	Resolve(r *http.Request, addr netip.Addr, out *rules.Geo)
}

// Noop resolves nothing; rules referencing geo simply see zero values.
type Noop struct{}

// Resolve implements Resolver.
func (Noop) Resolve(*http.Request, netip.Addr, *rules.Geo) {}

// Headers resolves geolocation from edge/CDN provided request headers
// (Cloudflare, Fastly, Vercel, CloudFront, ...). This is the cheapest source
// available and is tried before any database lookup.
type Headers struct{}

var countryHeaders = [...]string{
	"CF-IPCountry",
	"CloudFront-Viewer-Country",
	"X-Vercel-IP-Country",
	"Fastly-Geo-Country-Code",
	"X-Geo-Country",
}

var regionHeaders = [...]string{
	"CloudFront-Viewer-Country-Region",
	"X-Vercel-IP-Country-Region",
	"X-Geo-Region",
}

var cityHeaders = [...]string{
	"CloudFront-Viewer-City",
	"X-Vercel-IP-City",
	"X-Geo-City",
}

// Resolve implements Resolver.
func (Headers) Resolve(r *http.Request, _ netip.Addr, out *rules.Geo) {
	for _, h := range countryHeaders {
		if v := r.Header.Get(h); v != "" && v != "XX" {
			out.Country = v
			break
		}
	}
	for _, h := range regionHeaders {
		if v := r.Header.Get(h); v != "" {
			out.Region = v
			break
		}
	}
	for _, h := range cityHeaders {
		if v := r.Header.Get(h); v != "" {
			out.City = v
			break
		}
	}
}

// Chain tries each resolver in order and stops as soon as a country is known.
type Chain []Resolver

// Resolve implements Resolver.
func (c Chain) Resolve(r *http.Request, addr netip.Addr, out *rules.Geo) {
	for _, res := range c {
		res.Resolve(r, addr, out)
		if out.Country != "" {
			return
		}
	}
}

// MMDB resolves geolocation from MaxMind DB files (GeoIP2/GeoLite2 City and,
// optionally, ASN). Decoded records are recycled through a pool so a lookup
// costs one database traversal and no steady-state allocation.
type MMDB struct {
	city *maxminddb.Reader
	asn  *maxminddb.Reader
	pool sync.Pool
}

type cityRecord struct {
	City struct {
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"city"`
	Continent struct {
		Code string `maxminddb:"code"`
	} `maxminddb:"continent"`
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
		IsInEU  bool   `maxminddb:"is_in_european_union"`
	} `maxminddb:"country"`
	Location struct {
		Latitude  float64 `maxminddb:"latitude"`
		Longitude float64 `maxminddb:"longitude"`
		TimeZone  string  `maxminddb:"time_zone"`
	} `maxminddb:"location"`
	Postal struct {
		Code string `maxminddb:"code"`
	} `maxminddb:"postal"`
	Subdivisions []struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"subdivisions"`
	Traits struct {
		IsAnonymousProxy bool `maxminddb:"is_anonymous_proxy"`
	} `maxminddb:"traits"`
}

type asnRecord struct {
	Number uint32 `maxminddb:"autonomous_system_number"`
	Org    string `maxminddb:"autonomous_system_organization"`
}

type records struct {
	city cityRecord
	asn  asnRecord
}

// OpenMMDB opens the City database at cityPath and, when asnPath is non-empty,
// the ASN database as well.
func OpenMMDB(cityPath, asnPath string) (*MMDB, error) {
	m := &MMDB{pool: sync.Pool{New: func() any { return new(records) }}}
	if cityPath != "" {
		db, err := maxminddb.Open(cityPath)
		if err != nil {
			return nil, fmt.Errorf("opening city database %q: %w", cityPath, err)
		}
		m.city = db
	}
	if asnPath != "" {
		db, err := maxminddb.Open(asnPath)
		if err != nil {
			m.Close()
			return nil, fmt.Errorf("opening ASN database %q: %w", asnPath, err)
		}
		m.asn = db
	}
	return m, nil
}

// Close releases the memory-mapped databases.
func (m *MMDB) Close() error {
	var err error
	if m.city != nil {
		err = m.city.Close()
	}
	if m.asn != nil {
		if cerr := m.asn.Close(); err == nil {
			err = cerr
		}
	}
	return err
}

// Resolve implements Resolver.
func (m *MMDB) Resolve(_ *http.Request, addr netip.Addr, out *rules.Geo) {
	if !addr.IsValid() {
		return
	}
	rec := m.pool.Get().(*records)
	defer m.pool.Put(rec)

	if m.city != nil {
		rec.city = cityRecord{}
		if err := m.city.Lookup(addr).Decode(&rec.city); err == nil {
			c := &rec.city
			out.Country = c.Country.ISOCode
			out.InEU = c.Country.IsInEU
			out.Continent = c.Continent.Code
			out.City = c.City.Names["en"]
			out.PostalCode = c.Postal.Code
			out.Latitude = c.Location.Latitude
			out.Longitude = c.Location.Longitude
			out.TimeZone = c.Location.TimeZone
			out.IsAnonymous = c.Traits.IsAnonymousProxy
			if len(c.Subdivisions) > 0 {
				out.Region = c.Subdivisions[0].ISOCode
			}
		}
	}
	if m.asn != nil {
		rec.asn = asnRecord{}
		if err := m.asn.Lookup(addr).Decode(&rec.asn); err == nil {
			out.ASN = rec.asn.Number
			out.Org = rec.asn.Org
		}
	}
}
