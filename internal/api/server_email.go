package api

import (
	"context"
	"fmt"
	"net/http"
	"net/mail"
	"strings"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/email"
	"github.com/photonring/marineris-server/internal/store"
)

// The Server e-mail: the one SMTP account of the server. Every Administrator
// reads it, without its password; the Owner and Proxy & SSO Administrators
// change and test it.

func serverEmailView(e *store.ServerEmail) map[string]any {
	if e == nil {
		return map[string]any{"email": nil}
	}
	return map[string]any{"email": map[string]any{
		"host": e.Host, "port": e.Port, "security": e.Security, "username": e.Username, "sender": e.Sender,
		"password_set": e.Password != "",
	}}
}

func (s *Server) handleServerEmailGet(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	return ok(w, serverEmailView(rc.settings.Email))
}

// readServerEmail reads a submitted account and its password: the one
// submitted, or the saved one when it is left empty. The saved password is
// only ever used with the server it was typed for: otherwise, pointing the
// account at another server would reveal it.
func (s *Server) readServerEmail(r *http.Request, saved *store.ServerEmail) (next store.ServerEmail, password string, err error) {
	var req struct {
		Host     string `json:"host"`
		Port     int    `json:"port"`
		Security string `json:"security"`
		Username string `json:"username"`
		Password string `json:"password"`
		Sender   string `json:"sender"`
	}
	if err := decode(r, &req); err != nil {
		return next, "", err
	}
	next = store.ServerEmail{
		Host: strings.ToLower(strings.TrimSpace(req.Host)), Port: req.Port, Security: req.Security,
		Username: strings.TrimSpace(req.Username), Sender: strings.TrimSpace(req.Sender),
	}
	if err := authelia.ValidateServerEmail(next); err != nil {
		return next, "", err
	}
	if a, err := mail.ParseAddress(next.Sender); err == nil && a.Name != "" {
		next.Sender = a.String()
	}
	if req.Password != "" || saved == nil {
		if err := authelia.ValidateCredential(req.Password); err != nil {
			return next, "", fieldError("password", err.Error())
		}
		return next, req.Password, nil
	}
	if next.Host != saved.Host {
		return next, "", fieldError("password", "enter the password again: the host changed")
	}
	if next.Port != saved.Port {
		return next, "", fieldError("password", "enter the password again: the port changed")
	}
	password, err = email.Password(s.Box, *saved)
	return next, password, err
}

func (s *Server) handleServerEmailPut(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	saved := rc.settings.Email
	next, password, err := s.readServerEmail(r, saved)
	if err != nil {
		return err
	}
	newPassword := true
	if saved != nil {
		old, err := email.Password(s.Box, *saved)
		newPassword = err != nil || old != password
	}
	if newPassword {
		if next.Password, err = email.SealPassword(s.Box, password); err != nil {
			return err
		}
	} else {
		next.Password = saved.Password
	}
	if saved != nil && next == *saved {
		return ok(w, serverEmailView(saved))
	}
	err = s.Configs.SaveServerEmail(context.WithoutCancel(r.Context()), rc.actor(), "Server e-mail changed", &next)
	s.audit(r, rc, "email.settings", "", err == nil, serverEmailDiff(saved, next, newPassword))
	if err != nil {
		return saveError(err)
	}
	return ok(w, serverEmailView(&next))
}

func (s *Server) handleServerEmailDelete(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	if rc.settings.Email == nil {
		return store.ErrNotFound
	}
	err := s.Configs.SaveServerEmail(context.WithoutCancel(r.Context()), rc.actor(), "Server e-mail removed", nil)
	s.audit(r, rc, "email.remove", rc.settings.Email.Host, err == nil, "")
	if err != nil {
		return saveError(err)
	}
	return ok(w, serverEmailView(nil))
}

// handleServerEmailTest sends a test e-mail to the signed-in User, through
// the submitted account, or the saved one when none is submitted.
func (s *Server) handleServerEmailTest(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var account store.ServerEmail
	var password string
	var err error
	switch {
	case r.ContentLength != 0:
		account, password, err = s.readServerEmail(r, rc.settings.Email)
	case rc.settings.Email == nil:
		err = store.ErrNotFound
	default:
		account = *rc.settings.Email
		password, err = email.Password(s.Box, account)
	}
	if err != nil {
		return err
	}
	to := rc.settings.EmailOf(rc.user)
	body := "This is a test e-mail from " + rc.settings.HubTitle + ".\n\nThe Server e-mail works: the server can send messages through " + account.Host + ".\n"
	msg := ""
	if err := s.Email.Send(r.Context(), account, password, to, "Test e-mail", body); err != nil {
		msg = err.Error()
	} else if saved := rc.settings.Email; saved != nil && s.sameAccount(*saved, account, password) {
		s.emailWorked(r.Context(), *saved)
	}
	s.audit(r, rc, "email.test", to, msg == "", msg)
	return ok(w, map[string]any{"ok": msg == "", "to": to, "error": msg})
}

// sameAccount tells whether what was submitted is the saved account.
func (s *Server) sameAccount(saved, submitted store.ServerEmail, password string) bool {
	submitted.Password = saved.Password
	known, err := email.Password(s.Box, saved)
	return err == nil && submitted == saved && password == known
}

// serverEmailDiff lists the changed fields with their old and new values,
// for the audit log; of the password, only that it changed.
func serverEmailDiff(old *store.ServerEmail, next store.ServerEmail, newPassword bool) string {
	fields := func(e store.ServerEmail) [][2]string {
		return [][2]string{{"host", e.Host}, {"port", fmt.Sprint(e.Port)}, {"security", e.Security}, {"username", e.Username}, {"sender", e.Sender}}
	}
	var out []string
	for i, f := range fields(next) {
		before := "none"
		if old != nil {
			before = fields(*old)[i][1]
		}
		if before != f[1] {
			out = append(out, f[0]+": "+before+" → "+f[1])
		}
	}
	if newPassword {
		out = append(out, "password changed")
	}
	return strings.Join(out, "; ")
}
