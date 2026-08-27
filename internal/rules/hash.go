package rules

import (
	"net/netip"
	"net/url"
)

const (
	offset64 = 14695981039346656037
	prime64  = 1099511628211
)

// bucket maps a client address to a stable value in [0,100) using FNV-1a over
// the address bytes. It allocates nothing.
func bucket(addr netip.Addr) int {
	if !addr.IsValid() {
		return 0
	}
	h := uint64(offset64)
	b := addr.As16()
	for i := range b {
		h ^= uint64(b[i])
		h *= prime64
	}
	return int(h % 100)
}

func addrString(addr netip.Addr) string {
	if !addr.IsValid() {
		return ""
	}
	return addr.String()
}

func queryUnescape(s string) (string, error) { return url.QueryUnescape(s) }
