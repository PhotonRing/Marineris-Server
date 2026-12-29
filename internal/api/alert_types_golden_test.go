package api

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/photonring/marineris-server/internal/golden"
)

// The online demo offers the same types and thresholds, in the same words: its
// tests (web/src/demo/alerts.test.js) read the file.
func TestGoldenAlertTypes(t *testing.T) {
	t.Parallel()
	var offered struct {
		Types []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Opens string `json:"opens"`
			On    bool   `json:"on"`
		} `json:"types"`
		PercentLimits struct {
			Min int `json:"min"`
			Max int `json:"max"`
		} `json:"percent_limits"`
	}
	if err := json.Unmarshal(mustDo(t, newMeasured(t).admin, "GET", alertSettingsPath, nil).Raw, &offered); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(offered); err != nil {
		t.Fatal(err)
	}
	golden.Compare(t, "testdata/alert_types.golden.json", b.Bytes())
}
