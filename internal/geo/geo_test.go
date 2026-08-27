package geo

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/cl0ckt0wer/redirectd/internal/rules"
	"github.com/maxmind/mmdbwriter"
	"github.com/maxmind/mmdbwriter/mmdbtype"
)

func TestHeadersResolver(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	r.Header.Set("CF-IPCountry", "FR")
	r.Header.Set("X-Vercel-IP-Country-Region", "IDF")
	r.Header.Set("X-Vercel-IP-City", "Paris")

	var g rules.Geo
	Headers{}.Resolve(r, netip.Addr{}, &g)
	if g.Country != "FR" || g.Region != "IDF" || g.City != "Paris" {
		t.Fatalf("unexpected geo: %+v", g)
	}
}

func TestHeadersIgnoresUnknownCountry(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	r.Header.Set("CF-IPCountry", "XX")

	var g rules.Geo
	Headers{}.Resolve(r, netip.Addr{}, &g)
	if g.Country != "" {
		t.Fatalf("country = %q, want empty for XX", g.Country)
	}
}

func TestChainStopsAtFirstCountry(t *testing.T) {
	first := stub{rules.Geo{}}
	second := stub{rules.Geo{Country: "JP", City: "Tokyo"}}
	third := stub{rules.Geo{Country: "US"}}

	var g rules.Geo
	Chain{first, second, third}.Resolve(nil, netip.Addr{}, &g)
	if g.Country != "JP" || g.City != "Tokyo" {
		t.Fatalf("unexpected geo: %+v", g)
	}
}

type stub struct{ g rules.Geo }

func (s stub) Resolve(_ *http.Request, _ netip.Addr, out *rules.Geo) {
	if s.g.Country != "" {
		*out = s.g
	}
}

func TestNoopResolvesNothing(t *testing.T) {
	var g rules.Geo
	Noop{}.Resolve(nil, netip.MustParseAddr("1.1.1.1"), &g)
	if g != (rules.Geo{}) {
		t.Fatalf("noop resolver wrote %+v", g)
	}
}

func TestMMDBResolver(t *testing.T) {
	dir := t.TempDir()
	cityPath := writeCityDB(t, dir)
	asnPath := writeASNDB(t, dir)

	db, err := OpenMMDB(cityPath, asnPath)
	if err != nil {
		t.Fatalf("OpenMMDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var g rules.Geo
	db.Resolve(nil, netip.MustParseAddr("81.2.69.200"), &g)
	switch {
	case g.Country != "GB":
		t.Fatalf("country = %q", g.Country)
	case g.Continent != "EU":
		t.Fatalf("continent = %q", g.Continent)
	case g.City != "London":
		t.Fatalf("city = %q", g.City)
	case g.Region != "ENG":
		t.Fatalf("region = %q", g.Region)
	case g.PostalCode != "EC1":
		t.Fatalf("postal = %q", g.PostalCode)
	case g.TimeZone != "Europe/London":
		t.Fatalf("time zone = %q", g.TimeZone)
	case g.Latitude != 51.5142 || g.Longitude != -0.0931:
		t.Fatalf("coordinates = %f,%f", g.Latitude, g.Longitude)
	case !g.InEU:
		t.Fatal("in_eu = false")
	case g.ASN != 2856 || g.Org != "British Telecom":
		t.Fatalf("asn = %d %q", g.ASN, g.Org)
	}

	// Addresses outside the database leave the record empty rather than error.
	var miss rules.Geo
	db.Resolve(nil, netip.MustParseAddr("203.0.113.1"), &miss)
	if miss != (rules.Geo{}) {
		t.Fatalf("unknown address resolved to %+v", miss)
	}

	var invalid rules.Geo
	db.Resolve(nil, netip.Addr{}, &invalid)
	if invalid != (rules.Geo{}) {
		t.Fatalf("invalid address resolved to %+v", invalid)
	}
}

func TestOpenMMDBMissingFile(t *testing.T) {
	if _, err := OpenMMDB(filepath.Join(t.TempDir(), "nope.mmdb"), ""); err == nil {
		t.Fatal("expected an error for a missing database")
	}
}

func writeCityDB(t *testing.T, dir string) string {
	t.Helper()
	w, err := mmdbwriter.New(mmdbwriter.Options{DatabaseType: "GeoIP2-City", RecordSize: 24})
	if err != nil {
		t.Fatalf("mmdbwriter.New: %v", err)
	}
	_, network, err := net.ParseCIDR("81.2.69.192/28")
	if err != nil {
		t.Fatal(err)
	}
	record := mmdbtype.Map{
		"city":      mmdbtype.Map{"names": mmdbtype.Map{"en": mmdbtype.String("London")}},
		"continent": mmdbtype.Map{"code": mmdbtype.String("EU")},
		"country": mmdbtype.Map{
			"iso_code":             mmdbtype.String("GB"),
			"is_in_european_union": mmdbtype.Bool(true),
		},
		"location": mmdbtype.Map{
			"latitude":  mmdbtype.Float64(51.5142),
			"longitude": mmdbtype.Float64(-0.0931),
			"time_zone": mmdbtype.String("Europe/London"),
		},
		"postal":       mmdbtype.Map{"code": mmdbtype.String("EC1")},
		"subdivisions": mmdbtype.Slice{mmdbtype.Map{"iso_code": mmdbtype.String("ENG")}},
	}
	if err := w.Insert(network, record); err != nil {
		t.Fatalf("insert: %v", err)
	}
	return flush(t, w, filepath.Join(dir, "city.mmdb"))
}

func writeASNDB(t *testing.T, dir string) string {
	t.Helper()
	w, err := mmdbwriter.New(mmdbwriter.Options{DatabaseType: "GeoLite2-ASN", RecordSize: 24})
	if err != nil {
		t.Fatalf("mmdbwriter.New: %v", err)
	}
	_, network, err := net.ParseCIDR("81.2.69.192/28")
	if err != nil {
		t.Fatal(err)
	}
	record := mmdbtype.Map{
		"autonomous_system_number":       mmdbtype.Uint32(2856),
		"autonomous_system_organization": mmdbtype.String("British Telecom"),
	}
	if err := w.Insert(network, record); err != nil {
		t.Fatalf("insert: %v", err)
	}
	return flush(t, w, filepath.Join(dir, "asn.mmdb"))
}

func flush(t *testing.T, w *mmdbwriter.Tree, path string) string {
	t.Helper()
	var buf bytes.Buffer
	if _, err := w.WriteTo(&buf); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
