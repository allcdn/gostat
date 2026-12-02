package geo

import (
	"net/netip"
	"path/filepath"
	"testing"
)

func TestLocalAddressesDoNotRequireDatabase(t *testing.T) {
	r := New(filepath.Join(t.TempDir(), "missing.ipdb"))
	for _, raw := range []string{"127.0.0.1", "10.0.0.1", "fe80::1"} {
		info := r.Lookup(netip.MustParseAddr(raw))
		if info.Status != "local" {
			t.Errorf("%s status = %q, want local", raw, info.Status)
		}
	}
}

func TestLookupWithoutDatabaseIsUnknown(t *testing.T) {
	r := New(filepath.Join(t.TempDir(), "missing.ipdb"))
	info := r.Lookup(netip.MustParseAddr("114.114.114.114"))
	if info.Status != "unavailable" {
		t.Fatalf("status = %q, want unavailable", info.Status)
	}
}
