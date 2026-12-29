package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/alerts"
	"github.com/photonring/marineris-server/internal/email"
	"github.com/photonring/marineris-server/internal/message"
	"github.com/photonring/marineris-server/internal/services"
	"github.com/photonring/marineris-server/internal/store"
)

// The sending of the Alerts to their Destinations. The outbox (package alerts)
// has what is to be said; it is written here, when it is sent. A message leaves
// the server: it never holds logs, IP addresses, Usernames or error texts.

// correcting is how old an Alert about a change somebody is making has to be
// before it is sent: they are already looking at it.
const correcting = 2 * time.Minute

func sentAfter(a store.Alert) time.Duration {
	if a.Type == alertConfiguration || a.Type == alertDNSProfile {
		return correcting
	}
	return 0
}

// Why no Alert can go out by e-mail.
const (
	emailNoServer   = "no_server_email"
	emailUnreadable = "unreadable" // the saved password, with another master key
	emailNoAddress  = "no_address"
	emailOptedOut   = "all_opted_out"
)

// recipients are who gets the Alerts by e-mail, or why nobody does.
type recipients struct {
	addresses []string
	// certificates: the address is the one of the certificates.
	certificates bool
	problem      string
	password     string
}

// alertRecipients are the enabled Administrators who have an address and did not
// opt out. When none has an address, it is the one of the certificates.
func (s *Server) alertRecipients(ctx context.Context, st store.Settings) (recipients, error) {
	if st.Email == nil {
		return recipients{problem: emailNoServer}, nil
	}
	password, err := email.Password(s.Box, *st.Email)
	if err != nil {
		return recipients{problem: emailUnreadable}, nil //nolint:nilerr // the page says so
	}
	users, err := s.Store.ListUsers(ctx)
	if err != nil {
		return recipients{}, err
	}
	to := recipients{password: password}
	someAddress, someWant := false, false
	for _, u := range users {
		if !u.IsAdministrator() || u.Disabled {
			continue
		}
		someAddress = someAddress || u.Email != ""
		someWant = someWant || u.AlertEmails
		known := slices.ContainsFunc(to.addresses, func(a string) bool { return strings.EqualFold(a, u.Email) })
		if u.Email != "" && u.AlertEmails && !known {
			to.addresses = append(to.addresses, u.Email)
		}
	}
	switch {
	case len(to.addresses) > 0:
	case someAddress || !someWant:
		to.problem = emailOptedOut
	case st.ACMEEmail == "":
		to.problem = emailNoAddress
	default:
		to.addresses, to.certificates = []string{st.ACMEEmail}, true
	}
	return to, nil
}

// sendAlerts sends what is due, and returns before it has gone: a Destination
// that is slow holds up neither the watch nor the others.
func (s *Server) sendAlerts(ctx context.Context, at time.Time) {
	st, err := s.Store.GetSettings(ctx)
	if err != nil {
		return // what waits stays
	}
	to, err := s.alertRecipients(ctx, st)
	if err != nil {
		return
	}
	// An Alert goes to the Destinations of its level, and its end to those that
	// were told of it.
	wants := func(destination string, a store.Alert) bool {
		if destination == store.DestinationEmail && to.problem != "" {
			return false
		}
		if a.ClosedAt != nil {
			return st.Alerts.Uses(destination)
		}
		return slices.Contains(st.Alerts.SentTo(a.Level), destination)
	}
	for _, b := range s.outbox.Take(ctx, at, wants) {
		s.sending.Go(func() {
			outcome := alerts.Failed
			switch {
			case s.deliver(ctx, st, to, b):
				outcome = alerts.Sent
			case ctx.Err() != nil:
				outcome = alerts.Interrupted
			}
			s.outbox.Done(ctx, b, outcome)
		})
	}
}

// deliver writes a message and sends it to its Destination, once. It tells whether
// it was taken.
func (s *Server) deliver(ctx context.Context, st store.Settings, to recipients, b alerts.Batch) bool {
	m := alertMessage(st, b.Changes)
	if b.Destination == store.DestinationEmail {
		return s.emailAlerts(ctx, st, to, m)
	}
	return false
}

// emailAlerts sends a message to each recipient apart, who does not see the others.
// It went out when one of them has it.
func (s *Server) emailAlerts(ctx context.Context, st store.Settings, to recipients, m message.Message) bool {
	subject, body := m.Title(), emailBody(m)
	taken := 0
	for _, address := range to.addresses {
		err := s.Email.Send(ctx, *st.Email, to.password, address, subject, body)
		if err == nil {
			taken++
			continue
		}
		if ctx.Err() != nil {
			break
		}
		// The text of the error may hold an address: the test of the Server e-mail
		// shows it.
		why := "no answer, or no encrypted connection"
		var refusal *email.Refusal
		if errors.As(err, &refusal) {
			why = fmt.Sprintf("the SMTP server answered %d", refusal.Code)
		}
		s.Log.ErrorContext(ctx, "an e-mail about the Alerts was not sent: send a test e-mail from the Proxy & SSO page to know more", "why", why)
	}
	if taken > 0 {
		s.emailWorked(ctx, *st.Email)
	}
	return taken > 0
}

func (s *Server) emailWorked(ctx context.Context, account store.ServerEmail) {
	if err := s.Store.RecordEmailSuccess(context.WithoutCancel(ctx), account); err != nil {
		s.Log.ErrorContext(ctx, "the success of the Server e-mail was not recorded", "err", err)
	}
}

func emailBody(m message.Message) string {
	parts := m.Texts()
	if m.Link != "" {
		parts = append(parts, "Open the Alerts: "+m.Link)
	}
	return strings.Join(append(parts, "Sent by "+m.Server+" to its Administrators. Each of them can turn these e-mails off in their Account."), "\n\n") + "\n"
}

// alertMessage writes Alerts as they are now, with their times in the zone of the
// daily check.
func alertMessage(st store.Settings, changes []alerts.Change) message.Message {
	zone, err := time.LoadLocation(st.UpdateCheckZone)
	if err != nil {
		zone = time.UTC
	}
	m := newMessage(st)
	for _, c := range changes {
		a := c.Alert
		out := message.Alert{ID: a.ID, Event: message.Opened, Level: message.Level(a.Level), Type: a.Type, Title: alertTitle(a), Subject: alertSubject(a), OpenedAt: a.OpenedAt.In(zone)}
		if c.Event == alerts.Closed {
			out.Event, out.ResolvedAt = message.Resolved, a.ClosedAt.In(zone)
		} else {
			out.Value = alertValue(a)
		}
		m.Alerts = append(m.Alerts, out)
	}
	return m
}

// alertValue is the figure of an open Alert, "" when it has none. Once it is
// closed, the last one is no longer true.
func alertValue(a store.Alert) string {
	switch a.Kind {
	case kindDataDisk, kindDisk, kindMemory:
		return fmt.Sprintf("%d %%", a.Figures.Percent)
	case kindCertificate:
		if a.Figures.Expired {
			return "expired on " + a.Figures.Ends.Format("2 January 2006")
		}
		return "ends on " + a.Figures.Ends.Format("2 January 2006")
	case kindService:
		if a.Type != services.Unhealthy {
			return exitValue(a.Figures)
		}
	}
	return ""
}

// exitValue is how a container ended.
func exitValue(f store.AlertFigures) string {
	value := fmt.Sprintf("exit code %d", f.ExitCode)
	if f.OutOfMemory {
		value += ", out of memory"
	}
	if f.Unseen {
		value += ", nobody saw why"
	}
	return value
}

// handleAlertEmails is the choice of an Administrator to get the Alerts by e-mail.
func (s *Server) handleAlertEmails(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req struct {
		On *bool `json:"on"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.On == nil {
		return fieldError("on", "is required")
	}
	if *req.On != rc.user.AlertEmails {
		if err := s.Store.SetAlertEmails(r.Context(), rc.user.ID, *req.On); err != nil {
			return err
		}
		details := "off"
		if *req.On {
			details = "on"
		}
		s.audit(r, rc, "account.alert_emails", rc.actor(), true, details)
	}
	return ok(w, map[string]bool{"alert_emails": *req.On})
}
