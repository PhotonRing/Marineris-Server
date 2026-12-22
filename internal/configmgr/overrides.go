package configmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/pmezard/go-difflib/difflib"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/caddy"
	"github.com/photonring/marineris-server/internal/store"
)

// Inputs are the Proxy & SSO inputs a configuration version was made from.
type Inputs struct {
	Authelia store.AutheliaSettings `json:"authelia"`
	// Overrides are the Override texts, by component.
	Overrides map[string]string `json:"overrides"`
	// Suspended are the texts of Suspended Overrides, by component: stored,
	// but not in the configuration.
	Suspended map[string]string `json:"suspended,omitempty"`
	// Generated is the component's configuration without its Override: what
	// Administrators who may not see the Override are shown. Only set when
	// there is one.
	Generated []byte `json:"generated,omitempty"`
}

// recorded is false for the inputs of a version made before 0.2.3, which
// recorded none: only its files are known.
func (in Inputs) recorded() bool { return in.Overrides != nil }

func overrideCtx(component string) string { return "override:" + component }

func inputsCtx(component string) string { return "config-history-inputs:" + component }

// storedInputs collects the inputs as they are stored now.
func (m *Manager) storedInputs(ctx context.Context) (Inputs, error) {
	st, err := m.store.GetSettings(ctx)
	if err != nil {
		return Inputs{}, err
	}
	in := Inputs{Authelia: st.Authelia, Overrides: map[string]string{}, Suspended: map[string]string{}}
	list, err := m.store.ListOverrides(ctx)
	if err != nil {
		return Inputs{}, err
	}
	for _, o := range list {
		text, err := m.box.Open(o.Text, overrideCtx(o.Component))
		if err != nil {
			return Inputs{}, fmt.Errorf("cannot decrypt the %s Override: %w", o.Component, err)
		}
		if o.Suspended {
			in.Suspended[o.Component] = string(text)
		} else {
			in.Overrides[o.Component] = string(text)
		}
	}
	return in, nil
}

func (m *Manager) sealInputs(component string, in Inputs) (string, error) {
	if !in.recorded() {
		return "", nil
	}
	b, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	return m.box.Seal(b, inputsCtx(component))
}

// versionInputs opens the inputs recorded with a version, if any.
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

// renderCaddy does the same for Caddy's configuration.
func renderCaddy(in caddy.Input, from *Inputs) (cfg []byte, err error) {
	cfg, err = caddy.Build(in)
	from.Generated = nil
	text := from.Overrides[Caddy]
	if err != nil || text == "" {
		return cfg, err
	}
	from.Generated = cfg
	return caddy.BuildOverridden(in, text)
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
// stores the Override once the component runs with it, which ends a
// suspension. An empty text is no Override: use DeleteOverride.
func (m *Manager) SaveOverride(ctx context.Context, actor, component, text string) error {
	sealed, err := m.box.Seal([]byte(text), overrideCtx(component))
	if err != nil {
		return err
	}
	return m.changeOverride(ctx, overrideChange{
		actor: actor, component: component, text: text, reason: "Override saved", cleared: "saved again",
		store: func() error { return m.store.PutOverride(ctx, component, sealed, actor) },
	})
}

// DeleteOverride goes back to the generated configuration.
func (m *Manager) DeleteOverride(ctx context.Context, actor, component string) error {
	if _, err := m.store.GetOverride(ctx, component); err != nil {
		return err
	}
	return m.changeOverride(ctx, overrideChange{
		actor: actor, component: component, reason: "Override deleted", cleared: "deleted",
		store: func() error { return m.store.DeleteOverride(ctx, component) },
	})
}

type overrideChange struct {
	actor, component string
	text             string // "" for no Override
	reason           string // for the history
	cleared          string // what ends a suspension, for the audit log
	store            func() error
}

func (m *Manager) changeOverride(ctx context.Context, c overrideChange) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.component == Authelia {
		defer m.endLostAccessLocked(ctx)
	}
	from, err := m.storedInputs(ctx)
	if err != nil {
		return err
	}
	_, suspended := from.Suspended[c.component]
	save := func() error {
		err := c.store()
		if err == nil && suspended {
			m.audit(ctx, c.actor, "override.unsuspend", c.component, c.cleared)
		}
		return err
	}
	from.set(c.component, c.text)
	return m.saveInputsLocked(ctx, c.actor, c.reason, c.component, from, save)
}

// saveInputsLocked applies component's configuration made from from, as it is
// or not at all, then calls save to store what changed in it. When either
// fails, the component runs what is stored.
func (m *Manager) saveInputsLocked(ctx context.Context, actor, reason, component string, from Inputs, save func() error) error {
	if component == Caddy {
		return m.saveCaddyLocked(ctx, actor, reason, from, save)
	}
	st, err := m.store.GetSettings(ctx)
	if err != nil {
		return err
	}
	st.Authelia = from.Authelia
	in, err := m.autheliaInput(ctx, st)
	if err != nil {
		return &ApplyError{Component: Authelia, Stage: "render", Err: err}
	}
	err = m.applyAutheliaInputLocked(ctx, actor, reason, in, from, applyMode{saving: true})
	if err == nil {
		err = save()
	}
	if err != nil { // nothing happens when Authelia already runs what is stored
		m.revertAutheliaLocked(ctx, actor, reason)
	}
	return err
}

// saveCaddyLocked applies Caddy's configuration made from from, then calls
// save to store what changed in it.
func (m *Manager) saveCaddyLocked(ctx context.Context, actor, reason string, from Inputs, save func() error) error {
	if err := m.applyCaddyInputsLocked(ctx, actor, reason, from, applyMode{}); err != nil {
		m.revertUnrecordedCaddyLocked(ctx, actor, reason, err)
		return err
	}
	err := save()
	if err != nil {
		m.revertCaddyLocked(ctx, actor, reason)
	}
	return err
}

// revertCaddyLocked goes back to what is stored, so that Caddy never runs
// anything else.
func (m *Manager) revertCaddyLocked(ctx context.Context, actor, reason string) {
	stored, err := m.storedInputs(ctx)
	if err == nil {
		err = m.applyCaddyInputsLocked(ctx, actor, "revert: "+reason, stored, applyMode{})
	}
	m.logRevert(Caddy, err)
}

// revertUnrecordedCaddyLocked does so after a failed apply, when Caddy runs
// the new configuration all the same: after any other failure, it runs the
// previous one already, or refuses that one too.
func (m *Manager) revertUnrecordedCaddyLocked(ctx context.Context, actor, reason string, err error) {
	var ue *unrecordedError
	if errors.As(err, &ue) {
		m.revertCaddyLocked(ctx, actor, reason)
	}
}

func (in *Inputs) set(component, text string) {
	delete(in.Suspended, component)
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
	// Note says what of an accepted Override is left out for now.
	Note string `json:"note,omitempty"`
}

// Preview validates a change and shows its effect. It applies, stores and
// records nothing. Caddy itself is not asked about its configuration: its API
// can only load one, so it has its say when the change is applied.
func (m *Manager) Preview(ctx context.Context, component string, c Candidate) (*Preview, error) {
	m.mu.Lock() // the candidate folder is shared with the applies
	defer m.mu.Unlock()
	from, err := m.storedInputs(ctx)
	if err != nil {
		return nil, err
	}
	if component == Caddy {
		return m.previewCaddy(ctx, from, c)
	}
	return m.previewAuthelia(ctx, from, c)
}

func refusedPreview(err error) *Preview { return &Preview{Errors: []string{err.Error()}} }

func (m *Manager) previewCaddy(ctx context.Context, from Inputs, c Candidate) (*Preview, error) {
	in, err := m.CaddyInput(ctx)
	if err != nil {
		return nil, err
	}
	before, err := caddy.Build(in)
	if err != nil {
		return refusedPreview(err), nil
	}
	if c.Override != nil {
		from.set(Caddy, *c.Override)
	}
	after, err := renderCaddy(in, &from)
	if err != nil {
		return refusedPreview(err), nil
	}
	return m.changes(ctx, before, after)
}

func (m *Manager) previewAuthelia(ctx context.Context, from Inputs, c Candidate) (*Preview, error) {
	st, err := m.store.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	in, err := m.autheliaInput(ctx, st)
	if err != nil {
		return nil, err
	}
	if c.Override != nil {
		from.set(Authelia, "")
	}
	before, _, err := renderAuthelia(in, &from)
	if err != nil {
		return refusedPreview(err), nil
	}
	if c.Override != nil {
		from.set(Authelia, *c.Override)
	}
	if c.Settings != nil {
		in.Settings.Authelia = *c.Settings
	}
	after, users, err := renderAuthelia(in, &from)
	if err != nil {
		return refusedPreview(err), nil
	}
	p, err := m.changes(ctx, before, after)
	if err != nil {
		return nil, err
	}
	if c.Override != nil {
		p.Note = authelia.OverrideNote(in, *c.Override)
	}
	oidc, err := m.oidcFile(ctx, after)
	if err != nil {
		return nil, err
	}
	if err := m.validateAuthelia(ctx, after, users, oidc); err != nil {
		p.Valid, p.Errors = false, []string{err.Error()}
	}
	return p, nil
}

// changes is a valid Preview from one configuration to another.
func (m *Manager) changes(ctx context.Context, before, after []byte) (*Preview, error) {
	diff, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: difflib.SplitLines(string(m.Redact(ctx, before))), B: difflib.SplitLines(string(m.Redact(ctx, after))),
		FromFile: "before", ToFile: "after", Context: 3,
	})
	if err != nil {
		return nil, err
	}
	return &Preview{Valid: true, Errors: []string{}, Diff: diff}, nil
}
