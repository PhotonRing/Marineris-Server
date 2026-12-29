package validate

import (
	"encoding/json"
	"os"
	"testing"
)

// The cases are shared with the online demo (web/src/demo/webhooks.test.js), which
// refuses the same addresses in the same words.
func TestWebhookAddressesAreRefusedAsInTheDemo(t *testing.T) {
	b, err := os.ReadFile("testdata/webhook_addresses.json")
	if err != nil {
		t.Fatal(err)
	}
	var kinds map[string]struct {
		Accepted []string          `json:"accepted"`
		Refused  map[string]string `json:"refused"`
	}
	if err := json.Unmarshal(b, &kinds); err != nil {
		t.Fatal(err)
	}
	for kind, check := range map[string]func(string) error{"internet": WebhookAddress, "local": LocalWebhookAddress} {
		cases := kinds[kind]
		if len(cases.Accepted) == 0 || len(cases.Refused) == 0 {
			t.Fatalf("%s: cases are missing", kind)
		}
		for _, a := range cases.Accepted {
			if err := check(a); err != nil {
				t.Errorf("%s: %q: %v", kind, a, err)
			}
		}
		for a, want := range cases.Refused {
			if err := check(a); err == nil || err.Error() != want {
				t.Errorf("%s: %q: %v, want %q", kind, a, err, want)
			}
		}
	}
}
