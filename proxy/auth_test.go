package proxy

import "testing"

func TestParseSelector(t *testing.T) {
	cases := []struct {
		in       string
		user     string
		session  string
		ip       string
		cidr     int
		hasTTL   bool
		wantErr  bool
	}{
		{"alice", "alice", "", "", 0, false, false},
		{"alice-session-job1", "alice", "job1", "", 0, false, false},
		{"alice-session-job1-ttl-10-cidr-64", "alice", "job1", "", 64, true, false},
		{"alice-cidr-64", "alice", "", "", 64, false, false},
		{"alice-ip-240e-3b2-7673-2c30--abcd", "alice", "", "240e-3b2-7673-2c30--abcd", 0, false, false},
		{"alice-session-a-session-b", "alice", "", "", 0, false, true},
		{"alice-ip-::1-ttl-10", "alice", "", "", 0, false, true},
	}
	for _, c := range cases {
		sel, err := parseSelector(c.in)
		if (err != nil) != c.wantErr {
			t.Fatalf("%q: err=%v wantErr=%v", c.in, err, c.wantErr)
		}
		if c.wantErr {
			continue
		}
		if sel.user != c.user || sel.session != c.session || sel.ip != c.ip || sel.cidr != c.cidr || (sel.ttl > 0) != c.hasTTL {
			t.Fatalf("%q: got %+v", c.in, sel)
		}
	}
}
