package stacks

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Setting identifies what a finding is about. Two equal ones grant the same
// thing: the Owner accepts these, not the messages.
type Setting struct {
	Service string `json:"service,omitempty"`
	Setting string `json:"setting"`
	Value   string `json:"value"`
}

// Acceptance is an unsafe setting the Owner accepted for a stack. Its value can
// come from the stack's .env: it is kept sealed, as .env is.
type Acceptance struct {
	Setting
	By string    `json:"by"`
	At time.Time `json:"at"`
}

// ReadAcceptances decodes stored acceptances. Those about the options of a volume
// are read in the masked form findings have, in which both are compared.
func ReadAcceptances(b []byte) ([]Acceptance, error) {
	var out []Acceptance
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	for i, a := range out {
		if a.Service == "" && strings.HasPrefix(a.Setting.Setting, "volumes.") && strings.HasSuffix(a.Setting.Setting, ".driver_opts") {
			out[i].Value = maskedValue(a.Value)
		}
	}
	return out, nil
}

// State says what the policy makes of a stack.
type State string

const (
	// StateClear: nothing to report.
	StateClear State = "clear"
	// StateWaiting: only the Owner's acceptance is missing.
	StateWaiting State = "waiting"
	// StateAccepted: the Owner accepted every unsafe setting.
	StateAccepted State = "accepted"
	// StateRefused: a setting nobody can accept.
	StateRefused State = "refused"
)

// Review is what is told of a stack: its findings, each accepted or not, and
// the state they put it in.
type Review struct {
	Findings []Violation `json:"findings"`
	Policy   State       `json:"policy"`
}

// NewReview compares findings with what the Owner accepted. Each acceptance is
// worth one finding: the same setting found once more needs its own.
func NewReview(vs []Violation, accepted []Acceptance) Review {
	left := map[Setting]int{}
	for _, a := range accepted {
		left[a.Setting]++
	}
	r := Review{Findings: make([]Violation, 0, len(vs)), Policy: StateClear}
	for _, v := range vs {
		v.Accepted = false
		if v.Level == Unsafe && left[v.Key()] > 0 {
			left[v.Key()]--
			v.Accepted = true
		}
		switch {
		case v.Level != Unsafe:
			r.Policy = StateRefused
		case r.Policy == StateRefused:
		case !v.Accepted:
			r.Policy = StateWaiting
		case r.Policy == StateClear:
			r.Policy = StateAccepted
		}
		r.Findings = append(r.Findings, v)
	}
	return r
}

// Err is nil when the stack may be deployed, else a PolicyError with the
// findings that prevent it.
func (r Review) Err() error {
	return policyError(r.Findings, func(v Violation) bool { return !v.Accepted })
}

// Refusal is a PolicyError with the findings nobody can accept, or nil.
func (r Review) Refusal() error {
	return policyError(r.Findings, func(v Violation) bool { return v.Level != Unsafe })
}

func policyError(vs []Violation, blocks func(Violation) bool) error {
	var out []Violation
	for _, v := range vs {
		if blocks(v) {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return &PolicyError{Violations: out}
}

// Unsafe tells whether the stack has an unsafe setting, accepted or not. It is
// not known when the check found none and did not go to its end.
func (r Review) Unsafe() (unsafe, known bool) {
	if slices.ContainsFunc(r.Findings, func(v Violation) bool { return v.Level == Unsafe }) {
		return true, true
	}
	return false, !slices.ContainsFunc(r.Findings, func(v Violation) bool { return v.Partial })
}

// Key is what accepting the finding is about.
func (v Violation) Key() Setting { return Setting{v.Service, v.Setting, v.Value} }

// UnsafeSettings lists what the Owner has to accept, accepted or not.
func UnsafeSettings(vs []Violation) []Setting {
	out := []Setting{}
	for _, v := range vs {
		if v.Level == Unsafe {
			out = append(out, v.Key())
		}
	}
	return out
}

// SameSettings compares two lists whatever their order; an entry counts as many
// times as it is there.
func SameSettings(a, b []Setting) bool {
	return maps.Equal(countSettings(a), countSettings(b))
}

func countSettings(list []Setting) map[Setting]int {
	n := map[Setting]int{}
	for _, s := range list {
		n[s]++
	}
	return n
}

// KeepAccepted returns the acceptances that still match a finding. A check that
// did not go to its end cannot tell: they are all kept.
func KeepAccepted(vs []Violation, accepted []Acceptance) []Acceptance {
	if slices.ContainsFunc(vs, func(v Violation) bool { return v.Partial }) {
		return accepted
	}
	found := countSettings(UnsafeSettings(vs))
	var out []Acceptance
	for _, a := range accepted {
		if found[a.Setting] > 0 {
			found[a.Setting]--
			out = append(out, a)
		}
	}
	return out
}

// WrittenInFile lists the unsafe settings whose value the compose file holds by
// itself. The value of the others can come from .env, and must stay where .env
// can be read. When it cannot tell, a setting is left out.
func (m *Manager) WrittenInFile(ctx context.Context, name string, composeYAML []byte) []Setting {
	docs, err := documents(composeYAML)
	if err != nil {
		return nil
	}
	var literal bytes.Buffer
	enc := yaml.NewEncoder(&literal)
	for _, doc := range docs {
		if err := enc.Encode(withoutVariables(doc)); err != nil {
			return nil
		}
	}
	if err := enc.Close(); err != nil {
		return nil
	}
	project, _, err := m.parse(ctx, name, literal.Bytes(), nil)
	if err != nil || project == nil {
		return nil
	}
	// What the server has is left out: Docker reports the options a volume was
	// created with, which .env may have given.
	return UnsafeSettings(Check(project, m.policy(name)))
}

// withoutVariables drops the values that use a variable. An image, which a
// service cannot do without, gets a constant one.
func withoutVariables(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			if !usesVariable(e) {
				out[k] = withoutVariables(e)
			} else if k == "image" {
				out[k] = "image"
			}
		}
		return out
	case []any:
		out := []any{}
		for _, e := range x {
			if !usesVariable(e) {
				out = append(out, withoutVariables(e))
			}
		}
		return out
	}
	return v
}

func usesVariable(v any) bool {
	s, ok := v.(string)
	return ok && strings.Contains(strings.ReplaceAll(s, "$$", ""), "$")
}
