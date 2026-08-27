package rules

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func benchSet(b *testing.B, n int) *Set {
	b.Helper()
	specs := make([]Spec, 0, n+1)
	for i := range n {
		specs = append(specs, Spec{
			ID:     fmt.Sprintf("miss-%d", i),
			When:   fmt.Sprintf(`geo.country == "Z%d" and has_prefix("/none")`, i),
			Action: ActionSpec{Location: "https://miss.example"},
		})
	}
	specs = append(specs, Spec{
		ID:     "hit",
		When:   `geo.in_eu and has_prefix("/shop")`,
		Action: ActionSpec{LocationExpr: `"https://eu.example.com" + path`, PreserveQuery: true},
	})
	set, err := Compile(&File{Rules: specs})
	if err != nil {
		b.Fatalf("Compile: %v", err)
	}
	return set
}

func benchEnv(b *testing.B) *Env {
	b.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://example.com/shop/socks?utm=x", nil)
	env := NewEnv()
	env.Reset(r, netip.MustParseAddr("203.0.113.7"), time.Now())
	env.SetGeo(Geo{Country: "DE", InEU: true, Continent: "EU"})
	return env
}

func BenchmarkEval(b *testing.B) {
	for _, n := range []int{1, 10, 100} {
		b.Run(fmt.Sprintf("rules=%d", n+1), func(b *testing.B) {
			set := benchSet(b, n)
			env := benchEnv(b)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := set.Eval(env); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkEvalParallel(b *testing.B) {
	set := benchSet(b, 32)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		env := benchEnv(b)
		for pb.Next() {
			if _, err := set.Eval(env); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkEnvReset(b *testing.B) {
	r := httptest.NewRequest(http.MethodGet, "http://example.com/shop?utm=x", nil)
	addr := netip.MustParseAddr("203.0.113.7")
	now := time.Now()
	env := NewEnv()
	b.ReportAllocs()
	for range b.N {
		env.Reset(r, addr, now)
	}
}
