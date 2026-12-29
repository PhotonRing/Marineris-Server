package webhooks

import (
	"encoding/json"
	"os"
	"testing"
)

// The cases are shared with the online demo (web/src/demo/webhooks.test.js), which
// refuses the same addresses in the same words.
func TestTheAddressOfEachFormatIsRefusedAsInTheDemo(t *testing.T) {
	b, err := os.ReadFile("testdata/format_addresses.json")
	if err != nil {
		t.Fatal(err)
	}
	var formats map[string]struct {
		Accepted []string          `json:"accepted"`
		Refused  map[string]string `json:"refused"`
	}
	if err := json.Unmarshal(b, &formats); err != nil {
		t.Fatal(err)
	}
	for _, f := range Formats {
		cases := formats[f.ID]
		if len(cases.Accepted) == 0 {
			t.Errorf("%s: cases are missing", f.ID)
		}
		for _, a := range cases.Accepted {
			if err := f.CheckAddress(a); err != nil {
				t.Errorf("%s: %s: %v", f.ID, a, err)
			}
		}
		for a, want := range cases.Refused {
			if err := f.CheckAddress(a); err == nil || err.Error() != want {
				t.Errorf("%s: %s: %v, want %q", f.ID, a, err, want)
			}
		}
	}
}
