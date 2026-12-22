// Package golden compares the results of tests with recorded files, rewritten
// with -update-golden. Only tests import it.
package golden

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"testing"
)

var update = flag.Bool("update-golden", false, "rewrite golden files")

// Compare fails the test when got is not what the file holds.
func Compare(t *testing.T, file string, got []byte) {
	t.Helper()
	if *update {
		if err := os.WriteFile(file, got, 0o644); err != nil { //nolint:gosec // a file of the repository
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file) //nolint:gosec // named by the test
	if err != nil {
		t.Fatalf("missing golden file (run with -update-golden): %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s changed; review and run with -update-golden.\n--- got ---\n%s--- want ---\n%s", file, got, want)
	}
}

// Refusals are refused Overrides with their messages. The tests of the demo
// (web/src/demo) read the file: it must refuse them in the same words.
type Refusals []refusal

type refusal struct {
	Text  string `json:"text"`
	Error string `json:"error"`
}

// Add records a refusal, unless the text is too long for a file to review.
func (r *Refusals) Add(text string, err error) {
	if err != nil && len(text) < 4<<10 {
		*r = append(*r, refusal{text, err.Error()})
	}
}

// Compare is Compare for these refusals.
func (r Refusals) Compare(t *testing.T, file string) {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(r); err != nil {
		t.Fatal(err)
	}
	Compare(t, file, b.Bytes())
}
