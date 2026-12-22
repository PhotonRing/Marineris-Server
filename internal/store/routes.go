package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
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

// Route access levels (GLOSSARY: Route access).
const (
	AuthNone       = "none"       // Public
	AuthAuthelia   = "authelia"   // Signed-in: any User, through Authelia (2FA)
	AuthRestricted = "restricted" // Restricted: the route's Allow-list, through Authelia (2FA)
)

// UsesAuthelia reports whether a route access level goes through Authelia.
func UsesAuthelia(auth string) bool { return auth == AuthAuthelia || auth == AuthRestricted }

// AllowList is who a Restricted route admits: Users, and the members of
// Groups. Entries are stored by id: a Group rename follows, and deleting a
// User or a Group removes its entries.
type AllowList struct {
	Groups []AllowedGroup `json:"groups"`
	Users  []AllowedUser  `json:"users"`
}

// AllowedGroup is a Group on an Allow-list.
type AllowedGroup struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// AllowedUser is a User on an Allow-list.
type AllowedUser struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}

// NewAllowList returns an empty Allow-list (it admits no one), with
// non-nil lists so that it reads as [] in JSON.
func NewAllowList() AllowList {
	return AllowList{Groups: []AllowedGroup{}, Users: []AllowedUser{}}
}

// Subjects are the Allow-list's entries as Authelia subjects:
// "group:<name>", then "user:<username>".
func (a AllowList) Subjects() []string {
	var out []string
	for _, g := range a.Groups {
		out = append(out, "group:"+g.Name)
	}
	for _, u := range a.Users {
		out = append(out, "user:"+u.Username)
	}
	return out
}

// Names are the Allow-list's Group names, then its usernames.
func (a AllowList) Names() []string {
	out := []string{}
	for _, g := range a.Groups {
		out = append(out, g.Name)
	}
	for _, u := range a.Users {
		out = append(out, u.Username)
	}
	return out
}

// OpenTo reports whether u may open the route: Public and Signed-in routes
// are open to every User; a Restricted route only to the Users on its
// Allow-list, directly or through one of their Groups. There is no implicit
// access, for the Owner or the Administrators either. Whether the route is
// enabled is not considered here.
func (r *Route) OpenTo(u *User) bool {
	switch r.Auth {
	case AuthNone, AuthAuthelia:
		return true
	case AuthRestricted:
		direct, groups := r.AllowedThrough(u)
		return direct || len(groups) > 0
	}
	return false
}

// AllowedThrough tells why a Restricted route's Allow-list admits u: direct
// when u is on it, and the Groups of u that are on it.
func (r *Route) AllowedThrough(u *User) (direct bool, groups []string) {
	for _, a := range r.AllowList.Users {
		if a.ID == u.ID {
			direct = true
		}
	}
	for _, g := range r.AllowList.Groups {
		if slices.Contains(u.Groups, g.Name) {
			groups = append(groups, g.Name)
		}
	}
	return direct, groups
}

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

// HubEntry is how a route appears on the hub (app launcher).
type HubEntry struct {
	Visible  bool   `json:"visible"`
	Title    string `json:"title"`    // empty: the route name
	Subtitle string `json:"subtitle"` // optional
	HasIcon  bool   `json:"has_icon"` // read-only: the route has an icon of its own
	// IconLink shows the icon of a stack ("media") or of a service
	// ("media/jellyfin") instead (read-only: see SetRouteIconLink). Without
	// an icon of its own nor a link, a route to a stack's container shows
	// its service's icon.
	IconLink string `json:"icon_link"`
}

const routeCols = `id, name, host, path_prefix, kind, target, auth, rate_limit, enabled, created_at, updated_at,
	hub_visible, hub_title, hub_subtitle, EXISTS(SELECT 1 FROM route_icons i WHERE i.route_id = routes.id), hub_icon_link`

func scanRoute(row interface{ Scan(...any) error }) (*Route, error) {
	var r Route
	var target, rl string
	if err := row.Scan(&r.ID, &r.Name, &r.Host, &r.PathPrefix, &r.Kind, &target, &r.Auth, &rl, &r.Enabled, &r.CreatedAt, &r.UpdatedAt,
		&r.Hub.Visible, &r.Hub.Title, &r.Hub.Subtitle, &r.Hub.HasIcon, &r.Hub.IconLink); err != nil {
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
			`INSERT INTO routes(name, host, path_prefix, kind, target, auth, rate_limit, enabled, created_at, updated_at, hub_visible, hub_title, hub_subtitle)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.Name, r.Host, r.PathPrefix, r.Kind, t, r.Auth, rl, r.Enabled, now, now, r.Hub.Visible, r.Hub.Title, r.Hub.Subtitle)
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
		if err := writeAllowList(ctx, tx, id, r.AllowList); err != nil {
			return err
		}
		r.ID, r.CreatedAt, r.UpdatedAt = id, now, now
		return nil
	})
}

// writeAllowList replaces the Allow-list of a route.
func writeAllowList(ctx context.Context, tx *sql.Tx, routeID int64, a AllowList) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM route_allow WHERE route_id = ?`, routeID); err != nil {
		return err
	}
	for _, g := range a.Groups {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO route_allow(route_id, group_id) VALUES (?, ?)`, routeID, g.ID); err != nil {
			return allowErr(err)
		}
	}
	for _, u := range a.Users {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO route_allow(route_id, user_id) VALUES (?, ?)`, routeID, u.ID); err != nil {
			return allowErr(err)
		}
	}
	return nil
}

// allowErr: an entry naming a User or Group that does not exist.
func allowErr(err error) error {
	if strings.Contains(err.Error(), "FOREIGN KEY") {
		return ErrNotFound
	}
	return err
}

// allowLists returns the Allow-list of the route routeID, or of every
// route when routeID is 0, sorted by name.
func (s *Store) allowLists(ctx context.Context, routeID int64) (map[int64]*AllowList, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.route_id, COALESCE(g.id, 0), COALESCE(g.name, ''), COALESCE(u.id, 0), COALESCE(u.username, ''), COALESCE(u.display_name, '')
		FROM route_allow a LEFT JOIN groups g ON g.id = a.group_id LEFT JOIN users u ON u.id = a.user_id
		WHERE ? = 0 OR a.route_id = ?
		ORDER BY a.route_id, g.name, u.username`, routeID, routeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]*AllowList{}
	for rows.Next() {
		var rid, gid, uid int64
		var gname, username, display string
		if err := rows.Scan(&rid, &gid, &gname, &uid, &username, &display); err != nil {
			return nil, err
		}
		a := out[rid]
		if a == nil {
			na := NewAllowList()
			a = &na
			out[rid] = a
		}
		if gid != 0 {
			a.Groups = append(a.Groups, AllowedGroup{ID: gid, Name: gname})
		} else {
			a.Users = append(a.Users, AllowedUser{ID: uid, Username: username, DisplayName: display})
		}
	}
	return out, rows.Err()
}

func withAllowList(r *Route, lists map[int64]*AllowList) {
	if a := lists[r.ID]; a != nil {
		r.AllowList = *a
	} else {
		r.AllowList = NewAllowList()
	}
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
			 hub_visible = ?, hub_title = ?, hub_subtitle = ?, hub_icon_link = ? WHERE id = ?`,
			r.Name, r.Host, r.PathPrefix, r.Kind, t, r.Auth, rl, r.Enabled, r.UpdatedAt, r.Hub.Visible, r.Hub.Title, r.Hub.Subtitle, r.Hub.IconLink, r.ID)
		if isUnique(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return writeAllowList(ctx, tx, r.ID, r.AllowList)
	})
}

// GetRoute returns a route by ID.
func (s *Store) GetRoute(ctx context.Context, id int64) (*Route, error) {
	r, err := scanRoute(s.db.QueryRowContext(ctx, `SELECT `+routeCols+` FROM routes WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	lists, err := s.allowLists(ctx, id)
	if err != nil {
		return nil, err
	}
	withAllowList(r, lists)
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
	lists, err := s.allowLists(ctx, 0)
	if err != nil {
		return nil, err
	}
	for _, r := range out {
		withAllowList(r, lists)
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
	Acceptances string     `json:"-"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	DeployedAt  *time.Time `json:"deployed_at"`
}

const stackCols = `name, compose, env, acceptances, created_at, updated_at, deployed_at`

func scanStack(row interface{ Scan(...any) error }) (*Stack, error) {
	var st Stack
	var dep sql.NullTime
	if err := row.Scan(&st.Name, &st.Compose, &st.Env, &st.Acceptances, &st.CreatedAt, &st.UpdatedAt, &dep); err != nil {
		return nil, notFound(err)
	}
	st.DeployedAt = nullTime(dep)
	return &st, nil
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

// changedOrGone explains why asRead matched nothing.
func changedOrGone(ctx context.Context, tx *sql.Tx, name string) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM stacks WHERE name = ?`, name).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return ErrChanged
}

// UpdateStack replaces the compose file, env and acceptances of a stack, unless
// it is no longer read (ErrChanged).
func (s *Store) UpdateStack(ctx context.Context, read, st *Stack) error {
	st.UpdatedAt = s.now()
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE stacks SET compose = ?, env = ?, acceptances = ?, updated_at = ?`+asRead,
			st.Compose, st.Env, st.Acceptances, st.UpdatedAt, read.Name, read.Compose, read.Env, read.Acceptances)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n > 0 {
			return err
		}
		return changedOrGone(ctx, tx, read.Name)
	})
}

// AcceptStack replaces the acceptances of a stack, unless it is no longer read
// (ErrChanged). Its file did not change: neither does its date.
func (s *Store) AcceptStack(ctx context.Context, read *Stack, acceptances string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE stacks SET acceptances = ?`+asRead,
			acceptances, read.Name, read.Compose, read.Env, read.Acceptances)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n > 0 {
			return err
		}
		return changedOrGone(ctx, tx, read.Name)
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

// RenameStack renames a stack, with its new compose file, .env and acceptances
// (sealed for the new name), and moves its service icons. It fails with
// ErrChanged when the stack is no longer read.
func (s *Store) RenameStack(ctx context.Context, read, st *Stack) error {
	oldName := read.Name
	st.UpdatedAt = s.now()
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE stacks SET name = ?, compose = ?, env = ?, acceptances = ?, updated_at = ?`+asRead,
			st.Name, st.Compose, st.Env, st.Acceptances, st.UpdatedAt, oldName, read.Compose, read.Env, read.Acceptances)
		if isUnique(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return changedOrGone(ctx, tx, oldName)
		}
		_, err = tx.ExecContext(ctx, `UPDATE images SET key = ? || substr(key, ?) WHERE kind = ? AND substr(key, 1, ?) = ?`,
			st.Name+"/", len(oldName)+2, ImageService, len(oldName)+1, oldName+"/")
		return err
	})
}

// DeleteStack deletes a stack record.
func (s *Store) DeleteStack(ctx context.Context, name string) error {
	return s.execOne(ctx, `DELETE FROM stacks WHERE name = ?`, name)
}
