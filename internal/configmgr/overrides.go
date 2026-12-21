package configmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/pmezard/go-difflib/difflib"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/store"
)

// ErrNoOverride is returned for a component without Override support.
var ErrNoOverride = errors.New("this component has no Override")

// Inputs are the Proxy & SSO inputs a configuration version was made from.
type Inputs struct {
	Authelia store.AutheliaSettings `json:"authelia"`
	// Overrides are the Override texts, by component.
	Overrides map[string]string `json:"overrides"`
	// Generated is the component's configuration without its Override: what
	// Administrators who may not see the Override are shown. Only set when
	// there is one.
	Generated []byte `json:"generated,omitempty"`
}

func overrideCtx(component string) string { return "override:" + component }

func inputsCtx(component string) string { return "config-history-inputs:" + component }

// storedInputs collects the inputs as they are stored now.
func (m *Manager) storedInputs(ctx context.Context) (Inputs, error) {
	st, err := m.store.GetSettings(ctx)
	if err != nil {
		return Inputs{}, err
	}
	in := Inputs{Authelia: st.Authelia, Overrides: map[string]string{}}
	list, err := m.store.ListOverrides(ctx)
	if err != nil {
		return Inputs{}, err
	}
	for _, o := range list {
		text, err := m.box.Open(o.Text, overrideCtx(o.Component))
		if err != nil {
			return Inputs{}, fmt.Errorf("cannot decrypt the %s Override: %w", o.Component, err)
		}
		in.Overrides[o.Component] = string(text)
	}
	return in, nil
}

func (m *Manager) sealInputs(component string, in Inputs) (string, error) {
	if in.Overrides == nil { // a version from before inputs were recorded
		return "", nil
	}
	b, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	return m.box.Seal(b, inputsCtx(component))
}

// versionInputs opens the inputs recorded with a version. Overrides is nil
// for a version made before they were recorded.
func (m *Manager) versionInputs(v *store.ConfigVersion) (Inputs, error) {
	var in Inputs
	if v.Inputs == "" {
		return in, nil
	}
	b, err := m.box.Open(v.Inputs, inputsCtx(v.Component))
	if err != nil {
		return in, err
	}
	return in, json.Unmarshal(b, &in)
}

// Readable returns the configuration of a history version as text, not yet
// redacted. Without withOverride, the one Marineris generated, before the
// Override was merged in.
func (m *Manager) Readable(v *store.ConfigVersion, withOverride bool) ([]byte, error) {
	content, err := m.box.Open(v.Content, sealCtx(v.Component))
	if err != nil {
		return nil, err
	}
	var b autheliaBundle
	if v.Component == Authelia {
		if err := json.Unmarshal(content, &b); err != nil {
			return nil, err
		}
		content = b.Config
	}
	if v.Overridden && !withOverride {
		in, err := m.versionInputs(v)
		if err != nil {
			return nil, err
		}
		content = in.Generated
	}
	if v.Component == Authelia {
		content = joinAuthelia(content, b.Users)
	}
	return content, nil
}

// joinAuthelia shows Authelia's two files as one text.
func joinAuthelia(cfg, users []byte) []byte {
	return append(append(append([]byte{}, cfg...), "\n---\n"...), users...)
}

// renderAuthelia renders Authelia's files with the Override of from, and
// notes the generated configuration there when there is one.
func renderAuthelia(in authelia.Input, from *Inputs) (cfg, users []byte, err error) {
	cfg, users, err = authelia.Render(in)
	from.Generated = nil
	text := from.Overrides[Authelia]
	if err != nil || text == "" {
		return cfg, users, err
	}
	from.Generated = cfg
	cfg, err = authelia.RenderOverridden(in, text)
	return cfg, users, err
}

// Override returns a component's Override and its text, or store.ErrNotFound.
func (m *Manager) Override(ctx context.Context, component string) (*store.Override, string, error) {
	o, err := m.store.GetOverride(ctx, component)
	if err != nil {
		return nil, "", err
	}
	text, err := m.box.Open(o.Text, overrideCtx(component))
	return o, string(text), err
}

// SaveOverride applies a component's configuration with a new Override and
// stores the Override once the component runs with it. An empty text is no
// Override: use DeleteOverride.
func (m *Manager) SaveOverride(ctx context.Context, actor, component, text string) error {
	sealed, err := m.box.Seal([]byte(text), overrideCtx(component))
	if err != nil {
		return err
	}
	return m.changeOverride(ctx, actor, component, "Override saved", text, func() error {
		return m.store.PutOverride(ctx, component, sealed, actor)
	})
}

// DeleteOverride goes back to the generated configuration.
func (m *Manager) DeleteOverride(ctx context.Context, actor, component string) error {
	if _, err := m.store.GetOverride(ctx, component); err != nil {
		return err
	}
	return m.changeOverride(ctx, actor, component, "Override deleted", "", func() error {
		return m.store.DeleteOverride(ctx, component)
	})
}

func (m *Manager) changeOverride(ctx context.Context, actor, component, reason, text string, save func() error) error {
	if component != Authelia {
		return ErrNoOverride
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.store.GetSettings(ctx)
	if err != nil {
		return err
	}
	from, err := m.storedInputs(ctx)
	if err != nil {
		return err
	}
	from.set(component, text)
	return m.saveAutheliaLocked(ctx, actor, reason, st, from, save)
}

func (in *Inputs) set(component, text string) {
	if text == "" {
		delete(in.Overrides, component)
		return
	}
	in.Overrides[component] = text
}

// Candidate is a change to preview: one of its fields is set.
type Candidate struct {
	Override *string
	Settings *store.AutheliaSettings
}

// Preview is what a change would do.
type Preview struct {
	Valid  bool     `json:"valid"`
	Errors []string `json:"errors"`
	// Diff is a unified diff, secrets redacted: from the generated
	// configuration to the merged one for an Override, from the present
	// configuration to the next one for settings. Empty when nothing changes.
	Diff string `json:"diff"`
}

// Preview validates a change and shows its effect. It applies, stores and
// records nothing.
func (m *Manager) Preview(ctx context.Context, component string, c Candidate) (*Preview, error) {
	if component != Authelia {
		return nil, ErrNoOverride
	}
	m.mu.Lock() // the candidate folder is shared with the applies
	defer m.mu.Unlock()
	st, err := m.store.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	from, err := m.storedInputs(ctx)
	if err != nil {
		return nil, err
	}
	in, err := m.autheliaInput(ctx, st)
	if err != nil {
		return nil, err
	}
	if c.Override != nil {
		from.set(component, "")
	}
	refused := func(err error) *Preview { return &Preview{Errors: []string{err.Error()}} }
	before, _, err := renderAuthelia(in, &from)
	if err != nil {
		return refused(err), nil
	}
	if c.Override != nil {
		from.set(component, *c.Override)
	}
	if c.Settings != nil {
		in.Settings.Authelia = *c.Settings
	}
	after, users, err := renderAuthelia(in, &from)
	if err != nil {
		return refused(err), nil
	}
	diff, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: difflib.SplitLines(string(m.Redact(ctx, before))), B: difflib.SplitLines(string(m.Redact(ctx, after))),
		FromFile: "before", ToFile: "after", Context: 3,
	})
	if err != nil {
		return nil, err
	}
	p := &Preview{Valid: true, Errors: []string{}, Diff: diff}
	if err := m.validateAuthelia(ctx, after, users); err != nil {
		p.Valid, p.Errors = false, []string{err.Error()}
	}
	return p, nil
}
