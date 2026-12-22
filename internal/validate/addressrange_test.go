package validate

import (
	"net/netip"
	"strings"
	"testing"
)

func addressRange(t *testing.T, s string) AddressRange {
	t.Helper()
	r, err := ParseAddressRange(s)
	if err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	return r
}

func TestAnAddressOrRangeHasOneForm(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.7":              "192.0.2.7",
		"192.0.2.7/32":           "192.0.2.7",
		"203.0.113.77/28":        "203.0.113.64/28",
		"0.0.0.0/0":              "0.0.0.0/0",
		"2001:DB8:0:0::7":        "2001:db8::7",
		"2001:db8::7/128":        "2001:db8::7",
		"2001:db8::7/64":         "2001:db8::/64",
		"::ffff:203.0.113.9":     "203.0.113.9",
		"::ffff:cb00:7109":       "203.0.113.9",
		"::ffff:203.0.113.9/120": "203.0.113.0/24",
		"::ffff:0:0/96":          "0.0.0.0/0",
	} {
		r := addressRange(t, in)
		if r.String() != want {
			t.Errorf("%s: %s, want %s", in, r, want)
		}
		if r.IsRange() != strings.Contains(want, "/") {
			t.Errorf("%s: IsRange = %v", in, r.IsRange())
		}
		if r != addressRange(t, want) {
			t.Errorf("%s and %s are not the same", in, want)
		}
	}
	for _, bad := range []string{"", " 192.0.2.7", "192.0.2", "192.0.2.007", "192.0.2.0/33", "192.0.2.0/", "192.0.2.0/024", "fe80::1%eth0", "fe80::1%eth0/64",
		"example.com", "192.0.2.1-192.0.2.9", "192.0.2.0/255.255.255.0", "192.0.2.7\n", "192.0.2.7;id"} {
		if r, err := ParseAddressRange(bad); err == nil {
			t.Errorf("%q accepted as %s", bad, r)
		}
	}
}

func TestOverlapAndCover(t *testing.T) {
	for _, tc := range []struct {
		a, b             string
		overlaps, covers bool
	}{
		{"192.0.2.0/24", "192.0.2.7", true, true},
		{"192.0.2.7", "192.0.2.0/24", true, false},
		{"192.0.2.7", "192.0.2.7", true, true},
		{"192.0.2.0/24", "::ffff:192.0.2.7", true, true},
		{"192.0.2.0/25", "192.0.2.200", false, false},
		{"2001:db8::/32", "2001:db8:1::/48", true, true},
		{"2001:db8::/64", "2001:db8:0:1::1", false, false},
		{"0.0.0.0/0", "2001:db8::1", false, false},
		{"::/0", "192.0.2.7", false, false},
	} {
		a, b := addressRange(t, tc.a), addressRange(t, tc.b)
		if a.Overlaps(b) != tc.overlaps || b.Overlaps(a) != tc.overlaps {
			t.Errorf("%s overlaps %s: want %v both ways", a, b, tc.overlaps)
		}
		if a.Covers(b) != tc.covers {
			t.Errorf("%s covers %s: want %v", a, b, tc.covers)
		}
	}
	var none AddressRange
	if none.String() != "" || none.IsRange() || none.Overlaps(addressRange(t, "0.0.0.0/0")) || none.CheckWidth() == nil {
		t.Error("the zero value is an address")
	}
}

func TestWidthLimits(t *testing.T) {
	for in, wide := range map[string]bool{
		"192.0.2.7": false, "198.18.0.0/16": false, "198.18.0.0/15": true, "0.0.0.0/0": true,
		"2001:db8::1": false, "2001:db8::/32": false, "2001:d00::/31": true, "::/0": true,
		"::ffff:198.18.0.0/112": false, "::ffff:198.18.0.0/111": true, "::ffff:0:0/90": true, "::/64": true,
	} {
		if err := addressRange(t, in).CheckWidth(); (err != nil) != wide {
			t.Errorf("%s: %v", in, err)
		}
	}
}

func FuzzParseAddressRange(f *testing.F) {
	for _, s := range []string{"192.0.2.7", "192.0.2.7/24", "::ffff:192.0.2.7/100", "::ffff:0:0/90", "2001:db8::/32", "fe80::1%x", "1.2.3.4/-1", "$(id)"} {
		f.Add(s, "192.0.2.0/24")
	}
	f.Fuzz(func(t *testing.T, s, other string) {
		r, err := ParseAddressRange(s)
		if err != nil {
			return
		}
		canonical := r.String()
		if strings.Trim(canonical, "0123456789abcdef.:/") != "" {
			t.Fatalf("%q became %q, which is not only an address", s, canonical)
		}
		if again, err := ParseAddressRange(canonical); err != nil || again != r {
			t.Fatalf("%q is not its own canonical form: %v, %v", canonical, again, err)
		}
		if !r.Overlaps(r) || !r.Covers(r) {
			t.Fatalf("%s does not overlap itself", r)
		}
		// Whatever the form, the address typed belongs to the result.
		typed, _, _ := strings.Cut(s, "/")
		if a, err := netip.ParseAddr(typed); err == nil && !r.prefix.Contains(a) && !r.prefix.Contains(a.Unmap()) {
			t.Fatalf("%q became %s, which does not hold it", s, r)
		}
		if o, err := ParseAddressRange(other); err == nil {
			if r.Overlaps(o) != o.Overlaps(r) || r.Overlaps(o) != (r.Covers(o) || o.Covers(r)) {
				t.Fatalf("%s and %s: overlap and cover disagree", r, o)
			}
		}
	})
}
