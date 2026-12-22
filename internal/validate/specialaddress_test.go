package validate

import (
	"encoding/json"
	"net/netip"
	"os"
	"testing"
)

// The cases are shared with the online demo (web/src/demo/crowdsec/special.test.js).
func TestSpecialAddressesAreNamed(t *testing.T) {
	b, err := os.ReadFile("testdata/special_addresses.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Special map[string]string `json:"special"`
		Public  []string          `json:"public"`
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.Special) == 0 || len(cases.Public) == 0 {
		t.Fatal("cases are missing")
	}
	for in, want := range cases.Special {
		if got := addressRange(t, in).Special(); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
	for _, in := range cases.Public {
		if got := addressRange(t, in).Special(); got != "" {
			t.Errorf("%s: %q, want a public address", in, got)
		}
	}
}

func FuzzSpecial(f *testing.F) {
	for _, s := range []string{"10.0.0.1", "::ffff:10.0.0.1", "192.0.0.0/16", "fe80::/10", "::/0", "198.51.100.7", "2001:db8::/32"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		r, err := ParseAddressRange(s)
		if err != nil || r.Special() != "" {
			return
		}
		// Neither end of what passes is an address Go knows to be special.
		last := r.prefix.Addr().AsSlice()
		for i := r.prefix.Bits(); i < len(last)*8; i++ {
			last[i/8] |= 1 << (7 - i%8)
		}
		end, _ := netip.AddrFromSlice(last)
		for _, a := range []netip.Addr{r.prefix.Addr(), end} {
			if !a.IsGlobalUnicast() || a.IsPrivate() || a.Is4In6() {
				t.Fatalf("%q passes as public and holds %s", s, a)
			}
		}
	})
}
