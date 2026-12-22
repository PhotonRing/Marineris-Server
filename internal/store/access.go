package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// Access levels (GLOSSARY: Route access, OIDC client). An OIDC client is never
// Public.
const (
	AuthNone       = "none"       // Public
	AuthAuthelia   = "authelia"   // Signed-in: any User, through Authelia (2FA)
	AuthRestricted = "restricted" // Restricted: the Allow-list, through Authelia (2FA)
)

// UsesAuthelia reports whether an access level goes through Authelia.
func UsesAuthelia(auth string) bool { return auth == AuthAuthelia || auth == AuthRestricted }

// Access is who may open a route or sign in to an OIDC client. It is the one
// definition of who is admitted (docs/adr/0002): Admits.
type Access struct {
	Auth string `json:"auth"`
	// AllowList: who a Restricted route or client admits (empty otherwise).
	// Saving either replaces its Allow-list as a whole.
	AllowList AllowList `json:"allow_list"`
}

// Admits reports whether u is admitted: Public and Signed-in admit every User;
// Restricted only the Users on the Allow-list, directly or through one of their
// Groups. There is no implicit access, for the Owner or the Administrators
// either. Whether the route or client is enabled, and whether u can sign in at
// all (disabled, blocked by a Reset link), is not considered here.
func (a Access) Admits(u *User) bool {
	switch a.Auth {
	case AuthNone, AuthAuthelia:
		return true
	case AuthRestricted:
		direct, groups := a.AllowList.Holds(u)
		return direct || len(groups) > 0
	}
	return false
}

// Equal reports whether a and b admit the same Users and Groups. Their names
// alone do not tell: a Group and a User may share one.
func (a Access) Equal(b Access) bool {
	return a.Auth == b.Auth && slices.Equal(a.AllowList.Subjects(), b.AllowList.Subjects())
}

// AllowList is who a Restricted route or OIDC client admits: Users, and the
// members of Groups. Entries are stored by id: a Group rename follows, and
// deleting a User or a Group removes its entries.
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

// Holds tells how u is on the Allow-list: direct when they are on it
// themselves, and the Groups of u that are on it.
func (a AllowList) Holds(u *User) (direct bool, groups []string) {
	direct = slices.ContainsFunc(a.Users, func(x AllowedUser) bool { return x.ID == u.ID })
	groups = []string{}
	for _, g := range a.Groups {
		if slices.Contains(u.Groups, g.Name) {
			groups = append(groups, g.Name)
		}
	}
	return direct, groups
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

// allowTable is where the Allow-lists of the routes, or of the OIDC clients,
// are stored: their table, its column with the owner of an entry, and the
// owners' table.
type allowTable struct{ table, owner, owners string }

var (
	routeAllow  = allowTable{"route_allow", "route_id", "routes"}
	clientAllow = allowTable{"oidc_client_allow", "client_id", "oidc_clients"}
)

// write replaces the Allow-list of a route or client. An entry naming a User
// or Group that does not exist is ErrNotFound.
func (t allowTable) write(ctx context.Context, tx *sql.Tx, ownerID int64, a AllowList) error {
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s = ?`, t.table, t.owner), ownerID); err != nil {
		return err
	}
	add := func(column string, id int64) error {
		_, err := tx.ExecContext(ctx, fmt.Sprintf(`INSERT OR IGNORE INTO %s(%s, %s) VALUES (?, ?)`, t.table, t.owner, column), ownerID, id)
		if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
			return ErrNotFound
		}
		return err
	}
	for _, g := range a.Groups {
		if err := add("group_id", g.ID); err != nil {
			return err
		}
	}
	for _, u := range a.Users {
		if err := add("user_id", u.ID); err != nil {
			return err
		}
	}
	return nil
}

// allowLists are Allow-lists by the id of their route or client.
type allowLists map[int64]*AllowList

func (l allowLists) of(id int64) AllowList {
	if a := l[id]; a != nil {
		return *a
	}
	return NewAllowList()
}

// allowLists returns the Allow-list of one route or client, or of all when id
// is 0, sorted by name.
func (s *Store) allowLists(ctx context.Context, t allowTable, id int64) (allowLists, error) {
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`SELECT a.%[2]s, COALESCE(g.id, 0), COALESCE(g.name, ''), COALESCE(u.id, 0), COALESCE(u.username, ''), COALESCE(u.display_name, '')
		FROM %[1]s a LEFT JOIN groups g ON g.id = a.group_id LEFT JOIN users u ON u.id = a.user_id
		WHERE ? = 0 OR a.%[2]s = ?
		ORDER BY a.%[2]s, g.name, u.username`, t.table, t.owner), id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := allowLists{}
	for rows.Next() {
		var oid, gid, uid int64
		var gname, username, display string
		if err := rows.Scan(&oid, &gid, &gname, &uid, &username, &display); err != nil {
			return nil, err
		}
		a := out[oid]
		if a == nil {
			na := NewAllowList()
			a = &na
			out[oid] = a
		}
		if gid != 0 {
			a.Groups = append(a.Groups, AllowedGroup{ID: gid, Name: gname})
		} else {
			a.Users = append(a.Users, AllowedUser{ID: uid, Username: username, DisplayName: display})
		}
	}
	return out, rows.Err()
}

// GroupAccess is a Restricted route or OIDC client allowing a Group.
type GroupAccess struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Last: the Group is the only entry of the Allow-list, so without it
	// everyone is refused.
	Last bool `json:"last"`
}

// allowing lists the Restricted routes or clients allowing each Group, by
// Group id.
func (s *Store) allowing(ctx context.Context, t allowTable) (map[int64][]GroupAccess, error) {
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`SELECT a.group_id, o.id, o.name, (SELECT COUNT(*) FROM %[1]s b WHERE b.%[2]s = o.id) = 1
		FROM %[1]s a JOIN %[3]s o ON o.id = a.%[2]s
		WHERE a.group_id IS NOT NULL AND o.auth = ?
		ORDER BY o.name, o.id`, t.table, t.owner, t.owners), AuthRestricted)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]GroupAccess{}
	for rows.Next() {
		var gid int64
		var ga GroupAccess
		if err := rows.Scan(&gid, &ga.ID, &ga.Name, &ga.Last); err != nil {
			return nil, err
		}
		out[gid] = append(out[gid], ga)
	}
	return out, rows.Err()
}
