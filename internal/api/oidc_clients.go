package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/validate"
)

// OIDC clients: the apps that sign their users in through Authelia. Every
// Administrator manages them. The Client secret is only ever in the answer that
// made it: what is stored is its hash.

// maxCallbacks is far above what an app needs (Immich: 3).
const maxCallbacks = 20

type oidcClientView struct {
	*store.OIDCClient
	Domain string `json:"domain"` // "" once the domain is removed
	// Issuer is the address the app finds the portal at.
	Issuer string `json:"issuer"`
}

// oidcClientViews describes clients as the API returns them.
func (s *Server) oidcClientViews(ctx context.Context, rc *reqCtx, clients ...*store.OIDCClient) ([]oidcClientView, error) {
	domains, err := s.Store.ListDomains(ctx)
	if err != nil {
		return nil, err
	}
	out := []oidcClientView{}
	for _, c := range clients {
		v := oidcClientView{OIDCClient: c}
		for _, d := range domains {
			if c.DomainID != nil && *c.DomainID == d.ID {
				v.Domain, v.Issuer = d.Name, "https://"+rc.settings.AuthSubdomain+"."+d.Name
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Server) handleOIDCClientList(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	clients, err := s.Store.ListOIDCClients(r.Context())
	if err != nil {
		return err
	}
	views, err := s.oidcClientViews(r.Context(), rc, clients...)
	if err != nil {
		return err
	}
	return ok(w, views)
}

func (s *Server) handleOIDCClientGet(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	id, err := idParam(r)
	if err != nil {
		return err
	}
	c, err := s.Store.GetOIDCClient(r.Context(), id)
	if err != nil {
		return err
	}
	views, err := s.oidcClientViews(r.Context(), rc, c)
	if err != nil {
		return err
	}
	return ok(w, views[0])
}

// callbackAddresses checks the Callback addresses of a request.
func callbackAddresses(in []string) ([]string, error) {
	const field = "callback_addresses"
	var out []string
	for _, a := range in {
		a = strings.TrimSpace(a)
		if err := validate.CallbackAddress(a); err != nil {
			return nil, fieldError(field, strconv.Quote(a)+" "+err.Error())
		}
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	switch {
	case len(out) == 0:
		return nil, fieldError(field, "at least one is required")
	case len(out) > maxCallbacks:
		return nil, fieldError(field, "at most "+strconv.Itoa(maxCallbacks)+" are accepted")
	}
	return out, nil
}

func (s *Server) handleOIDCClientCreate(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req struct {
		ClientID  string   `json:"client_id"`
		Name      string   `json:"name"`
		DomainID  int64    `json:"domain_id"`
		Callbacks []string `json:"callback_addresses"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	c := &store.OIDCClient{ClientID: strings.TrimSpace(req.ClientID), Name: strings.TrimSpace(req.Name), DomainID: &req.DomainID, Enabled: true}
	if err := validate.DisplayName(c.Name); err != nil {
		return fieldError("name", err.Error())
	}
	if err := validate.ClientID(c.ClientID); err != nil {
		return fieldError("client_id", err.Error())
	}
	var err error
	if c.Callbacks, err = callbackAddresses(req.Callbacks); err != nil {
		return err
	}
	ctx := context.WithoutCancel(r.Context())
	domain, err := s.Store.GetDomain(ctx, req.DomainID)
	if errors.Is(err, store.ErrNotFound) {
		return fieldError("domain_id", "choose one of your domains")
	}
	if err != nil {
		return err
	}
	secret, hash, err := authelia.NewClientSecret()
	if err != nil {
		return err
	}
	c.SecretHash = hash

	taken := fieldError("client_id", "another client already has this ID")
	err = s.Configs.ChangeOIDCClients(ctx, rc.actor(), "OIDC client "+c.Name+" added", func(all []*store.OIDCClient) ([]*store.OIDCClient, error) {
		if slices.ContainsFunc(all, func(o *store.OIDCClient) bool { return strings.EqualFold(o.ClientID, c.ClientID) }) {
			return nil, taken
		}
		return append(slices.Clone(all), c), nil
	}, func(ctx context.Context) error { return s.Store.CreateOIDCClient(ctx, c) })
	s.audit(r, rc, "oidc_client.create", c.Name, err == nil,
		"client ID "+c.ClientID+"; domain "+domain.Name+"; Callback addresses: "+strings.Join(c.Callbacks, ", "))
	if err != nil {
		return err
	}
	views, err := s.oidcClientViews(ctx, rc, c)
	if err != nil {
		return err
	}
	return ok(w, struct {
		oidcClientView
		// ClientSecret is shown this once.
		ClientSecret string `json:"client_secret"`
	}{views[0], secret})
}

func (s *Server) handleOIDCClientDelete(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	id, err := idParam(r)
	if err != nil {
		return err
	}
	ctx := context.WithoutCancel(r.Context())
	c, err := s.Store.GetOIDCClient(ctx, id)
	if err != nil {
		return err
	}
	err = s.Configs.ChangeOIDCClients(ctx, rc.actor(), "OIDC client "+c.Name+" deleted", func(all []*store.OIDCClient) ([]*store.OIDCClient, error) {
		return slices.DeleteFunc(slices.Clone(all), func(o *store.OIDCClient) bool { return o.ID == id }), nil
	}, func(ctx context.Context) error { return s.Store.DeleteOIDCClient(ctx, id) })
	s.audit(r, rc, "oidc_client.delete", c.Name, err == nil, "client ID "+c.ClientID)
	if err != nil {
		return err
	}
	return ok(w, map[string]bool{"ok": true})
}
