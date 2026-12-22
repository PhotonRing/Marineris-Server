package configmgr

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/caddy"
	"github.com/photonring/marineris-server/internal/store"
)

// An Override that no longer fits never blocks another change: the component
// runs without it and it becomes a Suspended Override, until it is saved again
// or deleted (GLOSSARY).

// applyMode tells an apply apart from a plain one.
type applyMode struct {
	// saving: the version is recorded even when the files stay the same, so
	// that history has every saved input.
	saving bool
	// retrying: a failure was recorded already and is not recorded again.
	retrying bool
}

// refusedError: Authelia's own validation ran and refused a configuration.
type refusedError struct{ problems string }

func (e *refusedError) Error() string { return "authelia validate-config: " + e.problems }

// unhealthyError: a component did not answer during the whole health check.
type unhealthyError struct{ err error }

func (e *unhealthyError) Error() string { return e.err.Error() }
func (e *unhealthyError) Unwrap() error { return e.err }

// overrideFault says why a component's Override may be what made an apply
// fail; "" when it is not, as when Docker or Caddy cannot be reached. certain:
// Marineris refused the Override itself, so nothing else can be the cause.
func overrideFault(ctx context.Context, err error) (reason string, certain bool) {
	var ae *ApplyError
	if ctx.Err() != nil || !errors.As(err, &ae) {
		return "", false
	}
	var (
		co *caddy.OverrideError
		ao *authelia.OverrideError
		le *caddy.LoadError
		re *refusedError
		ue *unhealthyError
	)
	switch why := ae.Err; ae.Stage {
	case "validate":
		if errors.As(why, &co) || errors.As(why, &ao) {
			return why.Error(), true
		}
		if errors.As(why, &re) {
			return why.Error(), false
		}
	case "apply": // Caddy validates a configuration by loading it
		if errors.As(why, &le) {
			return why.Error(), false
		}
	case "health":
		if errors.As(why, &ue) {
			if ae.Component == Caddy {
				return "the configuration was accepted, but Caddy was not healthy with it: " + why.Error(), false
			}
			return "the configuration is valid, but Authelia did not start with it: " + why.Error(), false
		}
	}
	return "", false
}

// regenerate applies a component's configuration for a change that is not a
// save of its Override. When the Override makes it fail, the change goes
// through without the Override, which is suspended.
//
// Something being down for a moment must never suspend an Override. So the
// failure has to follow the Override: the configuration fails with it, runs
// without it, then fails with it again. The caller holds m.mu.
func (m *Manager) regenerate(ctx context.Context, component, actor, reason string, from Inputs, mode applyMode, apply func(Inputs, applyMode) error) error {
	err := apply(from, mode)
	if err == nil || from.Overrides[component] == "" {
		return err
	}
	why, certain := overrideFault(ctx, err)
	if why == "" {
		return err
	}
	if err := apply(from.without(component), applyMode{saving: true}); err != nil {
		return err // not the Override's fault, and this error cannot quote it
	}
	if !certain {
		err := apply(from, applyMode{saving: true, retrying: true})
		if err == nil {
			return nil
		}
		why, _ = overrideFault(ctx, err)
		var ae *ApplyError
		if why == "" || errors.As(err, &ae) && ae.Stage == "health" && !ae.RolledBack {
			return err
		}
	}
	return m.suspend(ctx, component, actor, reason, why)
}

const maxSuspendedReason = 1000 // characters

// suspend records that component runs without its Override.
func (m *Manager) suspend(ctx context.Context, component, actor, reason, why string) error {
	r := []rune(string(m.Redact(ctx, []byte(why))))
	if len(r) > maxSuspendedReason {
		r = append(r[:maxSuspendedReason], '…')
	}
	sealed, err := m.box.Seal([]byte(string(r)), reasonCtx(component))
	if err == nil {
		err = m.store.SuspendOverride(ctx, component, sealed)
	}
	if err != nil {
		// The change fails rather than dropping the Override in silence.
		return &ApplyError{Component: component, Stage: "suspend", Err: err}
	}
	// Every Administrator reads the log and the audit log: no reason there.
	m.log.Warn("Override suspended: the Proxy & SSO page says why", "component", component, "after", reason)
	m.audit(ctx, actor, "override.suspend", component, "after: "+reason)
	return nil
}

func (m *Manager) audit(ctx context.Context, actor, action, component, details string) {
	if err := m.store.Audit(context.WithoutCancel(ctx), store.AuditEntry{Actor: actor, Action: action, Target: component, Success: true, Details: details}); err != nil {
		m.log.Error("audit write failed", "err", err)
	}
}

func reasonCtx(component string) string { return "override-suspended:" + component }

// SuspendedOverrides returns why each Suspended Override is suspended, by
// component. For the Owner and Proxy & SSO Administrators only: a reason may
// quote the Override.
func (m *Manager) SuspendedOverrides(ctx context.Context) (map[string]string, error) {
	list, err := m.store.ListOverrides(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, o := range list {
		if !o.Suspended {
			continue
		}
		why, err := m.box.Open(o.SuspendedReason, reasonCtx(o.Component))
		if err != nil {
			why = []byte("it no longer fits the configuration")
		}
		out[o.Component] = string(why)
	}
	return out, nil
}

// ReinstateOverrides undoes the suspensions made since before (from
// SuspendedOverrides) by a change that did not happen after all. The caller
// then applies the previous configuration, with these Overrides again.
func (m *Manager) ReinstateOverrides(ctx context.Context, actor string, before map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reinstateLocked(ctx, actor, before)
}

func (m *Manager) reinstateLocked(ctx context.Context, actor string, before map[string]string) error {
	now, err := m.SuspendedOverrides(ctx)
	if err != nil {
		return err
	}
	for component := range now {
		if _, was := before[component]; was {
			continue
		}
		if err := m.store.ReinstateOverride(ctx, component); err != nil {
			return fmt.Errorf("reinstating the %s Override: %w", component, err)
		}
		m.audit(ctx, actor, "override.unsuspend", component, "the change was undone")
	}
	return nil
}

// without is in with a component's Override suspended.
func (in Inputs) without(component string) Inputs {
	out := in
	out.Overrides, out.Suspended = maps.Clone(in.Overrides), maps.Clone(in.Suspended)
	if out.Suspended == nil {
		out.Suspended = map[string]string{}
	}
	out.Suspended[component] = in.Overrides[component]
	delete(out.Overrides, component)
	return out
}
