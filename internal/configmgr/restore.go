package configmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/store"
)

// What a restore did with the component's Override.
const (
	OverrideUnchanged = "unchanged"
	OverrideRestored  = "restored"
	OverrideRemoved   = "removed"
	// OverrideSuspended: back as it was in that version, suspended.
	OverrideSuspended = "suspended"
)

// Restored says what a restore brought back.
type Restored struct {
	Component string
	// Inputs is false for a version made before they were recorded: its
	// files are back, the stored settings and Override are as they were.
	Inputs   bool
	Override string
	// Before and After are the Authelia settings.
	Before, After store.AutheliaSettings
}

// Restore goes back to a history version. It brings back the inputs that made
// that component's configuration (its Override, and for Authelia the Authelia
// settings), and renders them with the present routes, Users, Groups and other
// settings, like a save: the next change keeps them. The other component is
// left alone. When it fails, everything is as before; it never suspends an
// Override that was not suspended in that version.
func (m *Manager) Restore(ctx context.Context, actor string, versionID int64) (Restored, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, err := m.store.GetConfigVersion(ctx, versionID)
	if err != nil {
		return Restored{}, err
	}
	if v.Component == Authelia {
		defer m.endLostAccessLocked(ctx)
	}
	was, err := m.versionInputs(v)
	if err != nil {
		return Restored{}, fmt.Errorf("cannot read what version %d was made from: %w", versionID, err)
	}
	reason := fmt.Sprintf("rollback to version %d", versionID)
	if !was.recorded() {
		return Restored{Component: v.Component, Override: OverrideUnchanged}, m.reapplyLocked(ctx, actor, reason, v)
	}

	from, err := m.storedInputs(ctx)
	if err != nil {
		return Restored{}, err
	}
	next, how, err := m.overrideOf(ctx, actor, v, was)
	if err != nil {
		return Restored{}, err
	}
	out := Restored{Component: v.Component, Inputs: true, Override: how, Before: from.Authelia, After: from.Authelia}
	var settings *store.AutheliaSettings
	if v.Component == Authelia {
		from.Authelia, out.After, settings = was.Authelia, was.Authelia, &was.Authelia
	}
	_, wasSuspended := from.Suspended[v.Component]
	from.set(v.Component, was.Overrides[v.Component])
	if next.Suspended {
		from.Suspended[v.Component] = was.Suspended[v.Component]
	}
	return out, m.saveInputsLocked(ctx, actor, reason, v.Component, from, func() error {
		if err := m.store.RestoreInputs(ctx, next, settings); err != nil {
			return err
		}
		if next.Suspended != wasSuspended {
			action := "override.unsuspend"
			if next.Suspended {
				action = "override.suspend"
			}
			m.audit(ctx, actor, action, v.Component, fmt.Sprintf("version %d restored", versionID))
		}
		return nil
	})
}

// overrideOf is what to store as the Override of v's component to go back to
// v, made from was. Its Text is empty for none.
func (m *Manager) overrideOf(ctx context.Context, actor string, v *store.ConfigVersion, was Inputs) (store.Override, string, error) {
	next := store.Override{Component: v.Component, UpdatedBy: actor}
	text, suspended := was.Suspended[v.Component]
	if !suspended {
		text = was.Overrides[v.Component]
	}
	cur, curText, err := m.Override(ctx, v.Component)
	switch {
	case errors.Is(err, store.ErrNotFound):
		if text == "" {
			return next, OverrideUnchanged, nil
		}
	case err != nil:
		return next, "", err
	case text == "":
		return next, OverrideRemoved, nil
	case text == curText && suspended == cur.Suspended:
		// Kept as it is, with who saved it and why it is suspended.
		if suspended {
			return *cur, OverrideSuspended, nil
		}
		return *cur, OverrideUnchanged, nil
	}
	if next.Text, err = m.box.Seal([]byte(text), overrideCtx(v.Component)); err != nil || !suspended {
		return next, OverrideRestored, err
	}
	next.Suspended = true
	next.SuspendedReason, err = m.box.Seal(fmt.Appendf(nil, "it was already suspended in version %d, which was restored", v.ID), reasonCtx(v.Component))
	return next, OverrideSuspended, err
}

// reapplyLocked puts back the files of a version made before 0.2.3 as they
// were, except the Users' e-mails, the OIDC clients and the name Caddy reaches
// Marineris by, which are always the present ones. What is stored does not
// change, so the next change replaces them.
func (m *Manager) reapplyLocked(ctx context.Context, actor, reason string, v *store.ConfigVersion) error {
	if v.Component == Caddy {
		cfg, err := m.storedCaddy(v)
		if err != nil {
			return err
		}
		err = m.applyCaddyLocked(ctx, attempt{component: Caddy, actor: actor, reason: reason, content: cfg})
		m.revertUnrecordedCaddyLocked(ctx, actor, reason, err)
		return err
	}
	raw, err := m.Content(v)
	if err != nil {
		return err
	}
	var b autheliaBundle
	if err := json.Unmarshal(raw, &b); err != nil {
		return err
	}
	st, err := m.store.GetSettings(ctx)
	if err != nil {
		return err
	}
	present, err := m.store.ListUsers(ctx)
	if err != nil {
		return err
	}
	emails := map[string]string{}
	for _, u := range present {
		emails[u.Username] = u.AppEmail()
	}
	if b.Users, err = authelia.SetEmails(b.Users, emails); err != nil {
		return err
	}
	clients, err := m.store.ListOIDCClients(ctx)
	if err != nil {
		return err
	}
	if b.Config, err = authelia.SetClients(b.Config, renderedClients(clients)); err != nil {
		return err
	}
	if err := m.applyAutheliaLocked(ctx, attempt{component: Authelia, actor: actor, reason: reason}, st.Email, b.Config, b.Users); err != nil {
		m.revertAutheliaLocked(ctx, actor, reason)
		return err
	}
	return nil
}
