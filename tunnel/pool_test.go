package tunnel

import (
	"net/netip"
	"testing"
)

func TestPoolBasic(t *testing.T) {
	p := pool{netip.MustParsePrefix("2001:db8:1::/64"), netip.MustParsePrefix("2001:db8:abcd::/48")}
	for i := 0; i < 1000; i++ {
		a := p.random()
		if !p.contains(a) {
			t.Fatalf("random addr %s not in pool", a)
		}
	}
	first := p.sticky("alice-session-job1")
	if first != p.sticky("alice-session-job1") {
		t.Fatal("sticky not deterministic")
	}
	if p.sticky("alice-session-job1") == p.sticky("alice-session-job2") {
		t.Fatal("different keys collided")
	}
	if !p.contains(first) {
		t.Fatal("sticky addr not in pool")
	}
	seen := map[netip.Addr]bool{}
	for i := uint64(0); i < 16; i++ {
		a := p.spread(64, i)
		if !p.contains(a) {
			t.Fatalf("spread addr %s not in pool", a)
		}
		if seen[a] {
			t.Fatalf("spread addr %s repeated", a)
		}
		seen[a] = true
	}
}

func TestFill(t *testing.T) {
	pfx := netip.MustParsePrefix("2001:db8:1::/48")
	var host [16]byte
	host[15] = 0x42
	a := fill(pfx, host)
	if a.String() != "2001:db8:1::42" {
		t.Fatalf("fill got %s", a)
	}
}
