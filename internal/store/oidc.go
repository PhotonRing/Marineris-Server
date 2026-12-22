package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// OIDCClient is an app that signs its users in through Marineris's single
// sign-on (GLOSSARY: OIDC client).
type OIDCClient struct {
	ID int64 `json:"id"`
	// ClientID is the ID the app sends. It never changes.
	ClientID string `json:"client_id"`
	Name     string `json:"name"`
	// Public: the app cannot keep a secret, and has none (GLOSSARY: Public
	// client). It never changes.
	Public bool `json:"public"`
	// Preset is the ID of the preset the client was created from; "" for none. It
	// never changes, and the preset may be gone since.
	Preset string `json:"preset"`
	OIDCClientOptions
	// SecretHash is the hash of the Client secret, which is not kept; "" for a
	// Public client.
	SecretHash string   `json:"-"`
	Callbacks  []string `json:"callback_addresses"`
	// DomainID is the domain whose portal the app signs in at; nil once that
	// domain is removed.
	DomainID *int64 `json:"domain_id"`
	// Route is the route that serves the app; nil without one.
	Route *LinkedRoute `json:"route"`
	// Access is who may sign in to the app: any User, or Restricted.
	Access
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// LinkedRoute is the route an OIDC client is linked to.
type LinkedRoute struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// OIDCClientOptions adapt a client to what its app can do.
type OIDCClientOptions struct {
	// PKCE is required from the app (S256); always for a Public client.
	PKCE bool `json:"pkce"`
	// IDTokenClaims puts the name, e-mail and Groups in the ID token too.
	IDTokenClaims bool `json:"id_token_claims"`
	// RefreshTokens lets the app keep its Users signed in (offline_access).
	RefreshTokens bool `json:"refresh_tokens"`
	// SecretMethod is how the app sends its secret: one of
	// authelia.SecretMethods, "" for a Public client.
	SecretMethod string `json:"secret_method"`
}

// ClientRef names an OIDC client where something else tells of it.
type ClientRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// ClientRefs names those of clients that are concerned, in the same order.
func ClientRefs(clients []*OIDCClient, concerned func(*OIDCClient) bool) []ClientRef {
	out := []ClientRef{}
	for _, c := range clients {
		if concerned(c) {
			out = append(out, ClientRef{ID: c.ID, Name: c.Name})
		}
	}
	return out
}

// routeID is what is stored of the link; nil without one.
func (c *OIDCClient) routeID() *int64 {
	if c.Route == nil {
		return nil
	}
	return &c.Route.ID
}

const oidcCols = `id, client_id, name, public, preset, pkce, id_token_claims, refresh_tokens, secret_method, secret_hash, callbacks, domain_id, auth, enabled, created_at, updated_at,
	route_id, COALESCE((SELECT r.name FROM routes r WHERE r.id = route_id), '')`

func scanOIDCClient(row interface{ Scan(...any) error }) (*OIDCClient, error) {
	var c OIDCClient
	var callbacks string
	var domain, route sql.NullInt64
	var routeName string
	if err := row.Scan(&c.ID, &c.ClientID, &c.Name, &c.Public, &c.Preset, &c.PKCE, &c.IDTokenClaims, &c.RefreshTokens, &c.SecretMethod, &c.SecretHash, &callbacks, &domain, &c.Auth, &c.Enabled, &c.CreatedAt, &c.UpdatedAt, &route, &routeName); err != nil {
		return nil, notFound(err)
	}
	if domain.Valid {
		c.DomainID = &domain.Int64
	}
	if route.Valid {
		c.Route = &LinkedRoute{ID: route.Int64, Name: routeName}
	}
	return &c, json.Unmarshal([]byte(callbacks), &c.Callbacks)
}

// CreateOIDCClient inserts a client; ErrConflict when its client ID or its
// route is taken, ErrNotFound when its domain, its route, or a User or Group it
// admits, does not exist.
func (s *Store) CreateOIDCClient(ctx context.Context, c *OIDCClient) error {
	callbacks, err := json.Marshal(c.Callbacks)
	if err != nil {
		return err
	}
	now := s.now()
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO oidc_clients(client_id, name, public, preset, pkce, id_token_claims, refresh_tokens, secret_method, secret_hash, callbacks, domain_id, route_id, auth, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.ClientID, c.Name, c.Public, c.Preset, c.PKCE, c.IDTokenClaims, c.RefreshTokens, c.SecretMethod, c.SecretHash, string(callbacks), c.DomainID, c.routeID(), c.Auth, c.Enabled, now, now)
		switch {
		case isUnique(err):
			return ErrConflict
		case err != nil && strings.Contains(err.Error(), "FOREIGN KEY"):
			return ErrNotFound
		case err != nil:
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if err := clientAllow.write(ctx, tx, id, c.AllowList); err != nil {
			return err
		}
		c.ID, c.CreatedAt, c.UpdatedAt = id, now, now
		return nil
	})
}

// UpdateOIDCClient stores everything that can change of a client: not its
// client ID, its type nor its preset. ErrNotFound when the client, its domain, its route, or a User or
// Group it admits does not exist; ErrConflict when its route has another client.
func (s *Store) UpdateOIDCClient(ctx context.Context, c *OIDCClient) error {
	callbacks, err := json.Marshal(c.Callbacks)
	if err != nil {
		return err
	}
	now := s.now()
	err = s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE oidc_clients SET name = ?, pkce = ?, id_token_claims = ?, refresh_tokens = ?, secret_method = ?, secret_hash = ?, callbacks = ?, domain_id = ?, route_id = ?, auth = ?, enabled = ?, updated_at = ? WHERE id = ?`,
			c.Name, c.PKCE, c.IDTokenClaims, c.RefreshTokens, c.SecretMethod, c.SecretHash, string(callbacks), c.DomainID, c.routeID(), c.Auth, c.Enabled, now, c.ID)
		if isUnique(err) {
			return ErrConflict
		}
		if err != nil {
			if strings.Contains(err.Error(), "FOREIGN KEY") {
				return ErrNotFound
			}
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return ErrNotFound
		}
		return clientAllow.write(ctx, tx, c.ID, c.AllowList)
	})
	if err == nil {
		c.UpdatedAt = now
	}
	return err
}

// GetOIDCClient returns a client by ID.
func (s *Store) GetOIDCClient(ctx context.Context, id int64) (*OIDCClient, error) {
	c, err := scanOIDCClient(s.db.QueryRowContext(ctx, `SELECT `+oidcCols+` FROM oidc_clients WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	lists, err := clientAllow.allowLists(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	c.AllowList = lists.of(id)
	return c, nil
}

// ListOIDCClients returns all clients, by name.
func (s *Store) ListOIDCClients(ctx context.Context) ([]*OIDCClient, error) {
	return listOIDCClients(ctx, s.db)
}

func listOIDCClients(ctx context.Context, q querier) ([]*OIDCClient, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+oidcCols+` FROM oidc_clients ORDER BY name COLLATE NOCASE, client_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*OIDCClient{}
	for rows.Next() {
		c, err := scanOIDCClient(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	lists, err := clientAllow.allowLists(ctx, q, 0)
	if err != nil {
		return nil, err
	}
	for _, c := range out {
		c.AllowList = lists.of(c.ID)
	}
	return out, nil
}

// UsersAndClients returns all Users and all OIDC clients as they are at one
// moment: read one after the other, a Group renamed in between would belong to
// a User under one name and to an Allow-list under the other.
func (s *Store) UsersAndClients(ctx context.Context) (users []*User, clients []*OIDCClient, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if users, err = listUsers(ctx, tx); err != nil {
			return err
		}
		clients, err = listOIDCClients(ctx, tx)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return users, clients, nil
}

// OIDCClientsByRoute returns the clients linked to a route, by the route's id.
func (s *Store) OIDCClientsByRoute(ctx context.Context) (map[int64]*OIDCClient, error) {
	all, err := s.ListOIDCClients(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int64]*OIDCClient{}
	for _, c := range all {
		if c.Route != nil {
			out[c.Route.ID] = c
		}
	}
	return out, nil
}

// LinkOIDCClient links a client to a route, and changes nothing else of it.
func (s *Store) LinkOIDCClient(ctx context.Context, id, routeID int64) error {
	return s.execOne(ctx, `UPDATE oidc_clients SET route_id = ? WHERE id = ?`, routeID, id)
}

// DeleteOIDCClient deletes a client.
func (s *Store) DeleteOIDCClient(ctx context.Context, id int64) error {
	return s.execOne(ctx, `DELETE FROM oidc_clients WHERE id = ?`, id)
}

// Single values kept next to the settings.
const (
	oidcKeysKey      = "oidc_keys"
	portalAliasesKey = "portal_aliases"
)

func (s *Store) getValue(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	return v, notFound(err)
}

// OIDCKeys returns the sealed signing key and HMAC secret of the OIDC
// provider, or ErrNotFound before the first client.
func (s *Store) OIDCKeys(ctx context.Context) (string, error) { return s.getValue(ctx, oidcKeysKey) }

// CreateOIDCKeys stores them; they are never replaced (ErrConflict).
func (s *Store) CreateOIDCKeys(ctx context.Context, sealed string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)`, oidcKeysKey, sealed)
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// PortalAliases is what Marineris knows of Caddy's names on the apps network.
type PortalAliases struct {
	// Given are the names Marineris gave it: they tell its own from the others.
	Given []string `json:"given"`
	// All are the names it was last made to join with, in case it could not.
	All []string `json:"all"`
	// Away: Marineris made it leave, and has not seen it back since.
	Away bool `json:"away,omitempty"`
}

// PortalAliases returns them (none before the first OIDC client).
func (s *Store) PortalAliases(ctx context.Context) (PortalAliases, error) {
	var out PortalAliases
	v, err := s.getValue(ctx, portalAliasesKey)
	if errors.Is(err, ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal([]byte(v), &out)
}

// SetPortalAliases records them.
func (s *Store) SetPortalAliases(ctx context.Context, a PortalAliases) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, portalAliasesKey, string(b))
	return err
}
