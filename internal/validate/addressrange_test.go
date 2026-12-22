package validate

import (
	"encoding/json"
	"net/netip"
	"os"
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

// addressCases are shared with the online demo (web/src/demo/crowdsec/addresses.test.js).
func addressCases(t *testing.T) (cases struct {
	Forms   map[string]string `json:"forms"`
	Refused []string          `json:"refused"`
	Pairs   []struct {
		A, B             string
		Overlaps, Covers bool
	} `json:"pairs"`
	Widths map[string]string `json:"widths"`
}) {
	t.Helper()
	b, err := os.ReadFile("testdata/address_ranges.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.Forms) == 0 || len(cases.Refused) == 0 || len(cases.Pairs) == 0 || len(cases.Widths) == 0 {
		t.Fatal("cases are missing")
	}
	return cases
}

func TestAnAddressOrRangeHasOneForm(t *testing.T) {
	cases := addressCases(t)
	for in, want := range cases.Forms {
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
	for _, bad := range cases.Refused {
		if r, err := ParseAddressRange(bad); err == nil {
			t.Errorf("%q accepted as %s", bad, r)
		}
	}
}

func TestOverlapAndCover(t *testing.T) {
	for _, tc := range addressCases(t).Pairs {
		a, b := addressRange(t, tc.A), addressRange(t, tc.B)
		if a.Overlaps(b) != tc.Overlaps || b.Overlaps(a) != tc.Overlaps {
			t.Errorf("%s overlaps %s: want %v both ways", a, b, tc.Overlaps)
		}
		if a.Covers(b) != tc.Covers {
			t.Errorf("%s covers %s: want %v", a, b, tc.Covers)
		}
	}
	var none AddressRange
	if none.String() != "" || none.IsRange() || none.Overlaps(addressRange(t, "0.0.0.0/0")) || none.CheckWidth() == nil {
		t.Error("the zero value is an address")
	}
}

func TestWidthLimits(t *testing.T) {
	for in, want := range addressCases(t).Widths {
		got := ""
		if err := addressRange(t, in).CheckWidth(); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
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
