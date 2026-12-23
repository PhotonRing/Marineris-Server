package updates

import (
	"context"
	"slices"
	"strings"

	"github.com/photonring/marineris-server/internal/store"
)

// Actions of the audit log. The start is audited by whoever asks for it.
const (
	auditEnd    = "stack.update.end"
	auditReturn = "stack.update.return"
	// auditReturnEnd is how a return by hand ended.
	auditReturnEnd = "stack.return.end"
)

// auditEnd writes how an Update ended to the audit log, and its return apart.
func (m *Manager) auditEnd(ctx context.Context, u *store.Update) {
	write := func(action string, success bool, details string) {
		if err := m.Store.Audit(ctx, store.AuditEntry{Actor: u.Actor, Action: action, Target: u.Stack, Success: success, Details: details}); err != nil {
			m.Log.Error("audit write failed", "err", err)
		}
	}
	switch u.Outcome {
	case UpToDate:
		write(auditEnd, true, "already up to date")
	case Updated:
		write(auditEnd, true, images(u, false))
	case DownloadFailed:
		write(auditEnd, false, "nothing was replaced; "+why(u.Failure))
	default:
		action := auditReturn
		if u.Return {
			action = auditReturnEnd
		} else {
			write(auditEnd, false, images(u, false)+"; "+why(u.Failure))
		}
		details := images(u, true)
		if u.Return && !slices.ContainsFunc(u.Services, func(s store.UpdateService) bool { return s.Replaced }) {
			details = "nothing was replaced"
		}
		if u.ReturnFailure != nil {
			details += "; " + why(u.ReturnFailure)
		}
		write(action, u.Outcome == Returned, details)
	}
}

// images says from which image to which each service went.
func images(u *store.Update, returned bool) string {
	var out []string
	for _, s := range u.Services {
		from, to := short(s.Ran), short(s.New)
		if returned {
			from, to = to, from
		}
		switch {
		case returned && s.Stayed:
			out = append(out, s.Name+": stays on "+short(s.New))
		case s.New != "":
			out = append(out, s.Name+": "+from+" to "+to)
		case s.Follows:
			out = append(out, s.Name+": recreated with "+short(s.Ran))
		}
	}
	return strings.Join(out, ", ")
}

// short is a digest as Docker shows it.
func short(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	return id[:min(12, len(id))]
}

func why(f *store.UpdateFailure) string {
	if f.Service == "" {
		return f.Reason
	}
	return f.Service + ": " + f.Reason
}
