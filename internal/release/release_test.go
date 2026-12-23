package release

import "testing"

func TestParse(t *testing.T) {
	for s, want := range map[string]string{
		"0.2.8": "0.2.8", "v0.2.8": "0.2.8", "v10.20.30": "10.20.30", "0.3.0-rc.1": "0.3.0-rc.1",
	} {
		if v, ok := Parse(s); !ok || v.String() != want {
			t.Errorf("%q: %q, %v", s, v, ok)
		}
	}
	for _, s := range []string{"", "dev", "test", "v", "1.2", "1.2.3.4", "01.2.3", "+1.2.3", "1.2.-3", "vv1.2.3", " 1.2.3", "1.2.3 ",
		"1.2.3-", "1.2.3-rc/1", "1.2.3/../x", "1.2.99999999999", "1.2.3+build", "1.2.3-a\"b"} {
		if v, ok := Parse(s); ok {
			t.Errorf("%q is read as %s", s, v)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"v0.2.8", "0.3.0-rc.1", "dev"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, ok := Parse(s)
		if !ok {
			return
		}
		if again, ok := Parse(v.String()); !ok || again != v {
			t.Errorf("%q gives %q, which is another version", s, v)
		}
		if v.String() != s && "v"+v.String() != s {
			t.Errorf("%q gives %q", s, v)
		}
	})
}

func TestNewerThan(t *testing.T) {
	order := []string{"0.2.7", "0.2.8-rc.1", "0.2.8", "0.2.10", "0.10.0", "1.0.0"}
	for i, a := range order {
		for j, b := range order {
			va, _ := Parse(a)
			vb, _ := Parse(b)
			if va.NewerThan(vb) != (i > j) {
				t.Errorf("%s newer than %s: %v", a, b, i <= j)
			}
		}
	}
}
