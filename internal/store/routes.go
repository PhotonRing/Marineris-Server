package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// Route kinds.
const (
	RouteContainer = "container"
	RouteExternal  = "external"
	RouteStatic    = "static"
	RouteSPA       = "spa"
)

// RouteTarget describes where a route sends traffic. Which fields apply
// depends on the route kind.
type RouteTarget struct {
	// container
	Container string `json:"container,omitempty"`
	Port      int    `json:"port,omitempty"`
	// container and external: upstream speaks HTTPS
	UpstreamTLS bool `json:"upstream_tls,omitempty"`
	// external: base URL, e.g. https://192.168.1.10:8443
	URL string `json:"url,omitempty"`
	// external with upstream_tls: skip certificate verification (self-signed
	// appliances). Off by default.
	TLSInsecureSkipVerify bool `json:"tls_insecure_skip_verify,omitempty"`
	// static / spa: folder name below the static root
	Folder string `json:"folder,omitempty"`
}

// Route is a reverse-proxy route served by Caddy.
type Route struct {
	ID         int64       `json:"id"`
	Name       string      `json:"name"`
	Host       string      `json:"host"`
	PathPrefix string      `json:"path_prefix"`
	Kind       string      `json:"kind"`
	Target     RouteTarget `json:"target"`
	Auth       string      `json:"auth"`
	// AllowList: who a Restricted route admits (empty otherwise). Saving a
	// route replaces its Allow-list as a whole.
	AllowList AllowList `json:"allow_list"`
	// RateLimit overrides the default rate limit; nil means default.
	RateLimit *RateLimit `json:"rate_limit"`
	Enabled   bool       `json:"enabled"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	Hub       HubEntry   `json:"hub"`
}

// Access is who may open the route, whether it is enabled or not.
func (r *Route) Access() Access { return Access{Auth: r.Auth, AllowList: r.AllowList} }

// Hub visibility (GLOSSARY): who finds a route on the Hub.
const (
	HubHidden   = "hidden"   // no one
	HubUsers    = "users"    // the Users who may open it
	HubEveryone = "everyone" // Visitors too; only for a Public route
)

// OnUsersHub reports whether the route is a tile on u's Hub: it is on, shown on
// the Hub, and one they may open (Access.Admits). With OnVisitorsHub, the one
// definition of who sees a tile, for the list and the icons alike.
func (r *Route) OnUsersHub(u *User) bool {
	return r.Enabled && (r.Hub.Visibility == HubUsers || r.Hub.Visibility == HubEveryone) && r.Access().Admits(u)
}

// OnVisitorsHub reports whether the route is a tile for Visitors, once the Hub
// is open to them: it is on, shown to everyone and, whatever is stored, Public.
func (r *Route) OnVisitorsHub() bool {
	return r.Enabled && r.Hub.Visibility == HubEveryone && r.Auth == AuthNone
}

// HubEntry is how a route appears on the hub (app launcher).
type HubEntry struct {
	Visibility string `json:"visibility"` // HubHidden, HubUsers or HubEveryone
	Title      string `json:"title"`      // empty: the route name
	Subtitle   string `json:"subtitle"`   // optional
	HasIcon    bool   `json:"has_icon"`   // read-only: the route has an icon of its own
	// IconLink shows the icon of a stack ("media") or of a service
	// ("media/jellyfin") instead (read-only: see SetRouteIconLink). Without
	// an icon of its own nor a link, a route to a stack's container shows
	// its service's icon.
	IconLink string `json:"icon_link"`
}

const routeCols = `id, name, host, path_prefix, kind, target, auth, rate_limit, enabled, created_at, updated_at,
	hub_visibility, hub_title, hub_subtitle, EXISTS(SELECT 1 FROM route_icons i WHERE i.route_id = routes.id), hub_icon_link`

func scanRoute(row interface{ Scan(...any) error }) (*Route, error) {
	var r Route
	var target, rl string
	if err := row.Scan(&r.ID, &r.Name, &r.Host, &r.PathPrefix, &r.Kind, &target, &r.Auth, &rl, &r.Enabled, &r.CreatedAt, &r.UpdatedAt,
		&r.Hub.Visibility, &r.Hub.Title, &r.Hub.Subtitle, &r.Hub.HasIcon, &r.Hub.IconLink); err != nil {
		return nil, notFound(err)
	}
	if err := json.Unmarshal([]byte(target), &r.Target); err != nil {
		return nil, err
	}
	if rl != "" && rl != "{}" && rl != "null" {
		r.RateLimit = new(RateLimit)
		if err := json.Unmarshal([]byte(rl), r.RateLimit); err != nil {
			return nil, err
		}
	}
	return &r, nil
}

func routeJSON(r *Route) (string, string, error) {
	t, err := json.Marshal(r.Target)
	if err != nil {
		return "", "", err
	}
	rl := []byte("{}")
	if r.RateLimit != nil {
		if rl, err = json.Marshal(r.RateLimit); err != nil {
			return "", "", err
		}
	}
	return string(t), string(rl), nil
}

// CreateRoute inserts a route.
func (s *Store) CreateRoute(ctx context.Context, r *Route) error {
	t, rl, err := routeJSON(r)
	if err != nil {
		return err
	}
	now := s.now()
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO routes(name, host, path_prefix, kind, target, auth, rate_limit, enabled, created_at, updated_at, hub_visibility, hub_title, hub_subtitle)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.Name, r.Host, r.PathPrefix, r.Kind, t, r.Auth, rl, r.Enabled, now, now, r.Hub.Visibility, r.Hub.Title, r.Hub.Subtitle)
		if isUnique(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if err := routeAllow.write(ctx, tx, id, r.AllowList); err != nil {
			return err
		}
		r.ID, r.CreatedAt, r.UpdatedAt = id, now, now
		return nil
	})
}

// UpdateRoute replaces a route, its Allow-list and its icon link (not its
// own icon).
func (s *Store) UpdateRoute(ctx context.Context, r *Route) error {
	t, rl, err := routeJSON(r)
	if err != nil {
		return err
	}
	r.UpdatedAt = s.now()
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`UPDATE routes SET name = ?, host = ?, path_prefix = ?, kind = ?, target = ?, auth = ?, rate_limit = ?, enabled = ?, updated_at = ?,
			 hub_visibility = ?, hub_title = ?, hub_subtitle = ?, hub_icon_link = ? WHERE id = ?`,
			r.Name, r.Host, r.PathPrefix, r.Kind, t, r.Auth, rl, r.Enabled, r.UpdatedAt, r.Hub.Visibility, r.Hub.Title, r.Hub.Subtitle, r.Hub.IconLink, r.ID)
		if isUnique(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return routeAllow.write(ctx, tx, r.ID, r.AllowList)
	})
}

// GetRoute returns a route by ID.
func (s *Store) GetRoute(ctx context.Context, id int64) (*Route, error) {
	r, err := scanRoute(s.db.QueryRowContext(ctx, `SELECT `+routeCols+` FROM routes WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	lists, err := routeAllow.allowLists(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	r.AllowList = lists.of(id)
	return r, nil
}

// ListRoutes returns all routes.
func (s *Store) ListRoutes(ctx context.Context) ([]*Route, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+routeCols+` FROM routes ORDER BY host, path_prefix`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Route
	for rows.Next() {
		r, err := scanRoute(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	lists, err := routeAllow.allowLists(ctx, s.db, 0)
	if err != nil {
		return nil, err
	}
	for _, r := range out {
		r.AllowList = lists.of(r.ID)
	}
	return out, nil
}

// DeleteRoute deletes a route.
func (s *Store) DeleteRoute(ctx context.Context, id int64) error {
	return s.execOne(ctx, `DELETE FROM routes WHERE id = ?`, id)
}

// RouteIcon is the hub icon of a route.
type RouteIcon struct {
	ContentType string
	Data        []byte
	UpdatedAt   time.Time
}

// SetRouteIcon stores (or replaces) the icon of a route.
func (s *Store) SetRouteIcon(ctx context.Context, routeID int64, contentType string, data []byte) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO route_icons(route_id, content_type, data, updated_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(route_id) DO UPDATE SET content_type = excluded.content_type, data = excluded.data, updated_at = excluded.updated_at`,
		routeID, contentType, data, s.now())
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return ErrNotFound
	}
	return err
}

// GetRouteIcon returns the icon of a route.
func (s *Store) GetRouteIcon(ctx context.Context, routeID int64) (*RouteIcon, error) {
	var ic RouteIcon
	err := s.db.QueryRowContext(ctx, `SELECT content_type, data, updated_at FROM route_icons WHERE route_id = ?`, routeID).
		Scan(&ic.ContentType, &ic.Data, &ic.UpdatedAt)
	if err != nil {
		return nil, notFound(err)
	}
	return &ic, nil
}

// SetRouteIconLink links a route's hub icon to a stack or a service (""
// removes the link). It also bumps updated_at, which versions icon URLs.
func (s *Store) SetRouteIconLink(ctx context.Context, routeID int64, link string) error {
	return s.execOne(ctx, `UPDATE routes SET hub_icon_link = ?, updated_at = ? WHERE id = ?`, link, s.now(), routeID)
}

// DeleteRouteIcon removes the icon of a route.
func (s *Store) DeleteRouteIcon(ctx context.Context, routeID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM route_icons WHERE route_id = ?`, routeID)
	return err
}

// Stack is a docker-compose project managed by Marineris.
type Stack struct {
	Name    string `json:"name"`
	Compose string `json:"compose"`
	Env     string `json:"-"` // sealed .env contents
	// Acceptances are the unsafe settings the Owner accepted, sealed; "" when
	// there are none.
	Acceptances string `json:"-"`
	// FormerVolumes are the volumes it made under its former names, with the
	// name Docker files each one under. Only a rename changes them.
	FormerVolumes map[string]string `json:"-"`
	CreatedAt     time.Time         `json:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
	DeployedAt    *time.Time        `json:"deployed_at"`
}

// PendingChanges tells whether the stack has containers that its file may not
// describe, or was changed after its last deployment. hasContainers: when no
// deployment ever succeeded, its containers come from one that failed or from
// elsewhere, and the file is still to be applied.
func (st *Stack) PendingChanges(hasContainers bool) bool {
	if st.DeployedAt == nil {
		return hasContainers
	}
	return st.UpdatedAt.After(*st.DeployedAt)
}

const stackCols = `name, compose, env, acceptances, former_volumes, created_at, updated_at, deployed_at`

func scanStack(row interface{ Scan(...any) error }) (*Stack, error) {
	var st Stack
	var dep sql.NullTime
	var former string
	if err := row.Scan(&st.Name, &st.Compose, &st.Env, &st.Acceptances, &former, &st.CreatedAt, &st.UpdatedAt, &dep); err != nil {
		return nil, notFound(err)
	}
	st.DeployedAt = nullTime(dep)
	return &st, json.Unmarshal([]byte(former), &st.FormerVolumes)
}

// CreateStack inserts a stack.
func (s *Store) CreateStack(ctx context.Context, st *Stack) error {
	now := s.now()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO stacks(name, compose, env, acceptances, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		st.Name, st.Compose, st.Env, st.Acceptances, now, now)
	if isUnique(err) {
		return ErrConflict
	}
	st.CreatedAt, st.UpdatedAt = now, now
	return err
}

// asRead matches the stack only if it is still what the caller read: what was
// decided about its file, .env and acceptances holds for these.
const asRead = ` WHERE name = ? AND compose = ? AND env = ? AND acceptances = ?`

// updateAsRead sets columns of a stack, unless it is no longer read: it is gone
// (ErrNotFound) or was changed (ErrStackChanged). set is a constant of the caller.
func updateAsRead(ctx context.Context, tx *sql.Tx, read *Stack, set string, args ...any) error {
	res, err := tx.ExecContext(ctx, `UPDATE stacks SET `+set+asRead, append(args, read.Name, read.Compose, read.Env, read.Acceptances)...) //nolint:gosec // constants only, values are bound
	if isUnique(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stacks WHERE name = ?`, read.Name).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return ErrStackChanged
}

// UpdateStack replaces the compose file, env and acceptances of a stack, unless
// it is no longer read (ErrStackChanged). services and safety are those of the
// new file: the choices of Automatic updates that no longer hold end with it
// (SettleAutomatic).
func (s *Store) UpdateStack(ctx context.Context, read, st *Stack, services []string, safety Safety) (off AutomaticOff, err error) {
	st.UpdatedAt = s.now()
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if err := updateAsRead(ctx, tx, read, `compose = ?, env = ?, acceptances = ?, updated_at = ?`,
			st.Compose, st.Env, st.Acceptances, st.UpdatedAt); err != nil {
			return err
		}
		off, err = settleAutomatic(ctx, tx, st.Name, services, safety)
		return err
	})
	return off, err
}

// AcceptStack replaces the acceptances of a stack, unless it is no longer read
// (ErrStackChanged). Its file did not change: neither does its date.
func (s *Store) AcceptStack(ctx context.Context, read *Stack, acceptances string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		return updateAsRead(ctx, tx, read, `acceptances = ?`, acceptances)
	})
}

// MarkStackDeployed records a successful deployment.
func (s *Store) MarkStackDeployed(ctx context.Context, name string) error {
	return s.execOne(ctx, `UPDATE stacks SET deployed_at = ? WHERE name = ?`, s.now(), name)
}

// GetStack returns a stack by name.
func (s *Store) GetStack(ctx context.Context, name string) (*Stack, error) {
	return scanStack(s.db.QueryRowContext(ctx, `SELECT `+stackCols+` FROM stacks WHERE name = ?`, name))
}

// ListStacks returns all stacks.
func (s *Store) ListStacks(ctx context.Context) ([]*Stack, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+stackCols+` FROM stacks ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Stack
	for rows.Next() {
		st, err := scanStack(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// RenameStack renames a stack, with its new compose file, .env, acceptances
// (sealed for the new name) and former volumes, and moves its service icons. It fails with
// ErrStackChanged when the stack is no longer read. Routes follow its containers:
// follow gives the new name of each, and any other name as it is; rerouted tells
// whether a route changed.
func (s *Store) RenameStack(ctx context.Context, read, st *Stack, follow func(container string) string) (rerouted bool, err error) {
	oldName := read.Name
	st.UpdatedAt = s.now()
	former, err := json.Marshal(st.FormerVolumes)
	if err != nil {
		return false, err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if err := updateAsRead(ctx, tx, read, `name = ?, compose = ?, env = ?, acceptances = ?, former_volumes = ?, updated_at = ?`,
			st.Name, st.Compose, st.Env, st.Acceptances, string(former), st.UpdatedAt); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE images SET key = ? || substr(key, ?) WHERE kind = ? AND substr(key, 1, ?) = ?`,
			st.Name+"/", len(oldName)+2, ImageService, len(oldName)+1, oldName+"/"); err != nil {
			return err
		}
		if err := renameInHistory(ctx, tx, oldName, st.Name); err != nil {
			return err
		}
		if err := moveLeftOut(ctx, tx, oldName, st.Name); err != nil {
			return err
		}
		rerouted, err = s.reroute(ctx, tx, follow)
		return err
	})
	return rerouted && err == nil, err
}

// reroute changes the container of the routes that lead to one, and nothing
// else of them.
func (s *Store) reroute(ctx context.Context, tx *sql.Tx, follow func(string) string) (changed bool, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, COALESCE(json_extract(target, '$.container'), '') FROM routes WHERE kind = ?`, RouteContainer)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	to := map[int64]string{}
	for rows.Next() {
		var id int64
		var container string
		if err := rows.Scan(&id, &container); err != nil {
			return false, err
		}
		if now := follow(container); now != container {
			to[id] = now
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	for id, container := range to {
		if _, err := tx.ExecContext(ctx, `UPDATE routes SET target = json_set(target, '$.container', ?), updated_at = ? WHERE id = ?`, container, s.now(), id); err != nil {
			return false, err
		}
	}
	return len(to) > 0, nil
}

// DeleteStack deletes a stack record. Its closed Alerts stay in the history.
func (s *Store) DeleteStack(ctx context.Context, name string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM stacks WHERE name = ?`, name)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return cmp.Or(err, ErrNotFound)
		}
		if err := moveLeftOut(ctx, tx, name, ""); err != nil {
			return err
		}
		return leaveInHistory(ctx, tx, name)
	})
}
