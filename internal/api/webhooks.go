package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/message"
	"github.com/photonring/marineris-server/internal/outbound"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/validate"
	"github.com/photonring/marineris-server/internal/webhooks"
)

// The webhooks. Their addresses and tokens go to their receivers and nowhere
// else: the answers, the audit log and the log have the scheme and the host.

type webhookView struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Format string `json:"format"`
	// Scheme and Host are empty when the stored address cannot be read.
	Scheme string `json:"scheme"`
	Host   string `json:"host"`
	// Place is where the address is now: the internet, a route of this server or
	// the local network (package outbound).
	Place         outbound.Place `json:"place"`
	TokenSet      bool           `json:"token_set"`
	LastSuccessAt *time.Time     `json:"last_success_at"`
	// Used: some Alerts are sent to it.
	Used bool `json:"used"`
}

func (s *Server) webhookView(w *store.Webhook, hosts outbound.Hosts, st store.Settings) webhookView {
	t := s.webhookTarget(w)
	v := webhookView{ID: w.ID, Name: w.Name, Format: w.Format, TokenSet: t.Token != "", LastSuccessAt: w.LastSuccessAt, Used: st.Alerts.Uses(store.DestinationWebhook(w.ID))}
	v.Scheme, v.Host = t.Shown()
	v.Place = hosts.Now(t.Address, t.Place)
	return v
}

// ownHosts are the hosts of this server at this moment.
func (s *Server) ownHosts(ctx context.Context) (outbound.Hosts, error) {
	st, err := s.Store.GetSettings(ctx)
	if err != nil {
		return outbound.Hosts{}, err
	}
	reserved, err := s.portalHosts(ctx, st)
	if err != nil {
		return outbound.Hosts{}, err
	}
	if st.UIHost != "" {
		reserved[st.UIHost] = true
	}
	routes, err := s.Store.ListRoutes(ctx)
	return outbound.Hosts{Reserved: reserved, Routes: routes}, err
}

// webhookTarget opens the target of a webhook: without an address when it
// cannot be read (another master key).
func (s *Server) webhookTarget(w *store.Webhook) webhooks.Target {
	t, err := webhooks.Open(s.Box, w.ID, w.Target)
	if err != nil {
		return webhooks.Target{}
	}
	return t
}

func (s *Server) handleWebhookList(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	list, err := s.Store.ListWebhooks(r.Context())
	if err != nil {
		return err
	}
	hosts, err := s.ownHosts(r.Context())
	if err != nil {
		return err
	}
	views := []webhookView{}
	for _, wh := range list {
		views = append(views, s.webhookView(wh, hosts, rc.settings))
	}
	return ok(w, map[string]any{"formats": webhooks.Formats, "webhooks": views})
}

// webhookRequest is what the form sends. When a webhook is changed, an address
// or a token that is absent stays as it is; an empty token removes it.
type webhookRequest struct {
	Name   string `json:"name"`
	Format string `json:"format"`
	addressRequest
	Token *string `json:"token"`
}

// addressRequest is the address of a webhook or of the Heartbeat.
type addressRequest struct {
	Address *string `json:"address"`
	// Local: the address is on the local network. The Owner's choice.
	Local *bool `json:"local"`
}

func readWebhook(r *http.Request) (webhookRequest, webhooks.Format, error) {
	var req webhookRequest
	if err := decode(r, &req); err != nil {
		return req, webhooks.Format{}, err
	}
	req.Name = strings.TrimSpace(req.Name)
	if err := validate.DisplayName(req.Name); err != nil {
		return req, webhooks.Format{}, fieldError("name", err.Error())
	}
	f, known := webhooks.FormatOf(req.Format)
	if !known {
		return req, f, fieldError("format", "must be one of those offered")
	}
	return req, f, nil
}

// errLocalWebhook: someone else than the Owner adds or changes an address of the
// local network.
var errLocalWebhook = errors.New("only the Owner adds or changes a webhook on the local network")

// webhookContext is what a request is judged with.
type webhookContext struct {
	hosts outbound.Hosts
	owner bool
}

func (s *Server) webhookContext(r *http.Request, rc *reqCtx) (c webhookContext, err error) {
	if c.owner, err = s.allowed(r.Context(), rc.user, Owner); err != nil {
		return c, err
	}
	c.hosts, err = s.ownHosts(r.Context())
	return c, err
}

// place sets the address of next and its kind, which only a request that names
// one of the two changes: a route that is off for now stays a route.
func (req addressRequest) place(c webhookContext, next *webhooks.Target) error {
	wasLocal := next.Place == outbound.LocalNetwork
	local := wasLocal
	if req.Local != nil {
		local = *req.Local
	}
	if (local || wasLocal) && !c.owner {
		return errLocalWebhook
	}
	if req.Address != nil {
		next.Address = strings.TrimSpace(*req.Address)
	}
	check := validate.WebhookAddress
	if local {
		check = validate.LocalWebhookAddress
	}
	err := check(next.Address)
	if err == nil && (req.Address != nil || local != wasLocal) {
		next.Place, err = c.hosts.Place(next.Address, local)
	}
	if err != nil {
		return fieldError("address", err.Error())
	}
	return nil
}

// target is where the webhook leads after the request, in its format, given
// where it led.
func (req webhookRequest) target(c webhookContext, f webhooks.Format, saved webhooks.Target) (webhooks.Target, error) {
	next := saved
	if err := req.place(c, &next); err != nil {
		return next, err
	}
	if err := f.CheckAddress(next.Address); err != nil {
		return next, fieldError("address", err.Error())
	}
	switch {
	case f.Token == webhooks.TokenNone:
		if req.Token != nil && strings.TrimSpace(*req.Token) != "" {
			return next, fieldError("token", "this format has none: its address is enough")
		}
		next.Token = ""
	case req.Token != nil:
		next.Token = strings.TrimSpace(*req.Token)
	case saved.Token != "" && next.Address != saved.Address:
		// Sent elsewhere, the saved token would be revealed.
		if f.Token == webhooks.TokenRequired {
			return next, fieldError("token", "enter the token again: the address changed")
		}
		return next, fieldError("token", "enter the token again, or remove it: the address changed")
	}
	if next.Token == "" && f.Token == webhooks.TokenRequired {
		return next, fieldError("token", "is required")
	}
	if next.Token != "" {
		if err := validate.WebhookToken(next.Token); err != nil {
			return next, fieldError("token", err.Error())
		}
	}
	return next, nil
}

func (s *Server) handleWebhookAdd(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	req, format, err := readWebhook(r)
	if err != nil {
		return err
	}
	with, err := s.webhookContext(r, rc)
	if err != nil {
		return err
	}
	target, err := req.target(with, format, webhooks.Target{})
	if errors.Is(err, errLocalWebhook) {
		return s.refuseToNonOwner(r, rc, errNotAllowed.Code, req.Name, err.Error())
	}
	if err != nil {
		return err
	}
	wh := &store.Webhook{Name: req.Name, Format: req.Format}
	if err := s.Store.CreateWebhook(r.Context(), wh, func(id int64) (string, error) { return webhooks.Seal(s.Box, id, target) }); err != nil {
		return err
	}
	_, host := target.Shown()
	if target.Place == outbound.LocalNetwork {
		host += "; on the local network"
	}
	s.audit(r, rc, "webhook.add", wh.Name, true, host)
	return ok(w, s.webhookView(wh, with.hosts, rc.settings))
}

func (s *Server) handleWebhookChange(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	id, err := idParam(r)
	if err != nil {
		return err
	}
	req, format, err := readWebhook(r)
	if err != nil {
		return err
	}
	with, err := s.webhookContext(r, rc)
	if err != nil {
		return err
	}
	var details, name string
	wh, err := s.Store.UpdateWebhook(r.Context(), id, func(wh *store.Webhook) error {
		before, saved := *wh, s.webhookTarget(wh)
		name = wh.Name
		next, err := req.target(with, format, saved)
		if err != nil {
			return err
		}
		wh.Name, wh.Format = req.Name, req.Format
		if next != saved || wh.Format != before.Format {
			// What worked was something else.
			wh.LastSuccessAt = nil
			if wh.Target, err = webhooks.Seal(s.Box, id, next); err != nil {
				return err
			}
		}
		details = webhookDiff(before, *wh, saved, next)
		return nil
	})
	if errors.Is(err, errLocalWebhook) {
		return s.refuseToNonOwner(r, rc, errNotAllowed.Code, name, err.Error())
	}
	if err != nil {
		return err
	}
	s.audit(r, rc, "webhook.change", wh.Name, true, details)
	return ok(w, s.webhookView(wh, with.hosts, rc.settings))
}

// webhookDiff says what changed, for the audit log: of the address and the
// token, only that they did.
func webhookDiff(before, after store.Webhook, from, to webhooks.Target) string {
	out := []string{hostDiff(from, to)}
	if before.Name != after.Name {
		out = append(out, "name: "+before.Name+" → "+after.Name)
	}
	if before.Format != after.Format {
		out = append(out, "format: "+before.Format+" → "+after.Format)
	}
	out = append(out, addressDiff(from, to)...)
	switch {
	case from.Token == to.Token:
	case to.Token == "":
		out = append(out, "token removed")
	default:
		out = append(out, "token changed")
	}
	return strings.Join(out, "; ")
}

// hostDiff is the host, with the former one when it changed.
func hostDiff(from, to webhooks.Target) string {
	_, was := from.Shown()
	_, host := to.Shown()
	if was != "" && was != host {
		return was + " → " + host
	}
	return host
}

func addressDiff(from, to webhooks.Target) []string {
	var out []string
	if from.Address != to.Address {
		out = append(out, "address changed")
	}
	if was, is := from.Place == outbound.LocalNetwork, to.Place == outbound.LocalNetwork; is && !was {
		out = append(out, "now on the local network")
	} else if was && !is {
		out = append(out, "no longer on the local network")
	}
	return out
}

func (s *Server) handleWebhookDelete(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	wh, err := s.webhookOf(r)
	if err != nil {
		return err
	}
	used, err := s.deleteWebhook(r.Context(), wh.ID)
	if err != nil {
		return err
	}
	_, host := s.webhookTarget(wh).Shown()
	if used {
		host += "; no longer a destination of the Alerts"
	}
	s.audit(r, rc, "webhook.delete", wh.Name, true, host)
	return ok(w, map[string]bool{"ok": true})
}

// deleteWebhook keeps apart from a change of the Alert settings, which could
// choose the webhook as it goes.
func (s *Server) deleteWebhook(ctx context.Context, id int64) (used bool, err error) {
	s.alertsMu.Lock()
	defer s.alertsMu.Unlock()
	return s.Store.DeleteWebhook(ctx, id)
}

// webhookOf is the webhook a request names.
func (s *Server) webhookOf(r *http.Request) (*store.Webhook, error) {
	id, err := idParam(r)
	if err != nil {
		return nil, err
	}
	return s.Store.GetWebhook(r.Context(), id)
}

// handleWebhookTest sends a test to the saved address: no step-up.
func (s *Server) handleWebhookTest(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	wh, err := s.webhookOf(r)
	if err != nil {
		return err
	}
	res, err := s.sendToWebhook(r.Context(), wh, newMessage(rc.settings))
	if err != nil {
		return err
	}
	_, host := s.webhookTarget(wh).Shown()
	s.audit(r, rc, "webhook.test", wh.Name, res.OK, host+": "+res.String())
	return ok(w, webhookTestView{res, res.Why.Text()})
}

type webhookTestView struct {
	webhooks.Result
	// Why nothing was sent, when it is known.
	Why string `json:"why,omitempty"`
}

// newMessage starts a message of this server. As it is, it is a test.
func newMessage(st store.Settings) message.Message {
	m := message.Message{Server: st.HubTitle}
	if st.UIHost != "" {
		m.Link = "https://" + st.UIHost + "/alerts"
	}
	return m
}

// sendToWebhook sends a message to a webhook once, and notes that it worked.
// The error says that the webhook, or what it is judged with, cannot be read; how
// the receiver took the message, or why it was not sent, is in the Result.
func (s *Server) sendToWebhook(ctx context.Context, wh *store.Webhook, m message.Message) (webhooks.Result, error) {
	f, known := webhooks.FormatOf(wh.Format)
	t := s.webhookTarget(wh)
	if !known || t.Address == "" {
		return webhooks.Result{}, &Error{Status: http.StatusConflict, Code: codeUnreadable, Message: "the stored address cannot be read: edit the webhook and enter it again"}
	}
	hosts, err := s.ownHosts(ctx)
	if err != nil {
		return webhooks.Result{}, err
	}
	res := s.Webhooks.Send(ctx, hosts, f, t, m)
	if res.OK {
		current, err := s.Store.RecordWebhookSuccess(context.WithoutCancel(ctx), wh)
		if err != nil {
			s.Log.Error("the success of a webhook was not recorded", "webhook", wh.ID, "err", err)
		}
		if current || err != nil {
			s.outbox.Works(ctx, store.DestinationWebhook(wh.ID))
		}
	}
	return res, nil
}
