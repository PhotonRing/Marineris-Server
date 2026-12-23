package api

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/photonring/marineris-server/internal/store"
)

// Who may open a route or sign in to an OIDC client, as requests give it and
// the audit log tells it. Who is admitted is store.Access.Admits.

// allowListRequest is an Allow-list as requests give it: Users by id, Groups by
// name.
type allowListRequest struct {
	Users  []int64  `json:"users"`
	Groups []string `json:"groups"`
}

// resolveAccess is the access with this level, which the caller checked, and
// this Allow-list: a Restricted route or client (what) admits at least one
// existing User or Group; the others have no Allow-list.
func (s *Server) resolveAccess(ctx context.Context, what, auth string, list *allowListRequest) (store.Access, error) {
	const field = "allow_list"
	out := store.Access{Auth: auth, AllowList: store.NewAllowList()}
	if list == nil {
		list = &allowListRequest{}
	}
	empty := len(list.Users) == 0 && len(list.Groups) == 0
	if auth != store.AuthRestricted {
		if !empty {
			return out, fieldError(field, "only a Restricted "+what+" has an Allow-list")
		}
		return out, nil
	}
	if empty {
		return out, fieldError(field, "a Restricted "+what+" admits at least one User or Group")
	}
	groups, err := s.Store.ListGroups(ctx)
	if err != nil {
		return out, err
	}
	for _, name := range list.Groups {
		i := slices.IndexFunc(groups, func(g *store.Group) bool { return strings.EqualFold(g.Name, strings.TrimSpace(name)) })
		if i < 0 {
			return out, fieldError(field, "unknown Group "+strconv.Quote(name))
		}
		if g := (store.AllowedGroup{ID: groups[i].ID, Name: groups[i].Name}); !slices.Contains(out.AllowList.Groups, g) {
			out.AllowList.Groups = append(out.AllowList.Groups, g)
		}
	}
	users, err := s.Store.ListUsers(ctx)
	if err != nil {
		return out, err
	}
	for _, id := range list.Users {
		i := slices.IndexFunc(users, func(u *store.User) bool { return u.ID == id })
		if i < 0 {
			return out, fieldError(field, "unknown User "+strconv.FormatInt(id, 10))
		}
		if u := (store.AllowedUser{ID: id, Username: users[i].Username, DisplayName: users[i].DisplayName}); !slices.Contains(out.AllowList.Users, u) {
			out.AllowList.Users = append(out.AllowList.Users, u)
		}
	}
	slices.SortFunc(out.AllowList.Groups, func(a, b store.AllowedGroup) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(out.AllowList.Users, func(a, b store.AllowedUser) int { return cmp.Compare(a.Username, b.Username) })
	return out, nil
}

// accessText describes the access of a route in the audit log. A Group and a
// User may have the same name: it says which one is meant.
func accessText(a store.Access) string {
	switch a.Auth {
	case store.AuthNone:
		return "Public"
	case store.AuthAuthelia:
		return "Signed-in"
	}
	var names []string
	for _, g := range a.AllowList.Groups {
		names = append(names, "Group "+g.Name)
	}
	for _, u := range a.AllowList.Users {
		names = append(names, "User "+u.Username)
	}
	return "Restricted to " + cmp.Or(strings.Join(names, ", "), "no one")
}

// visibilityText describes the Hub visibility of a route in the audit log.
func visibilityText(v string) string {
	switch v {
	case store.HubEveryone:
		return "everyone"
	case store.HubUsers:
		return "Users"
	}
	return "no one"
}

// clientAccessText is accessText for an OIDC client.
func clientAccessText(a store.Access) string {
	if a.Auth == store.AuthAuthelia {
		return "any User"
	}
	return accessText(a)
}

// allowListsLeft is the audit detail of a deleted Group or User: the
// Allow-lists (of the routes and OIDC clients named) it was removed from.
func allowListsLeft(routes, clients []string) string {
	var of []string
	if len(routes) > 0 {
		of = append(of, strings.Join(routes, ", "))
	}
	switch len(clients) {
	case 0:
	case 1:
		of = append(of, "the OIDC client "+clients[0])
	default:
		of = append(of, "the OIDC clients "+strings.Join(clients, ", "))
	}
	if len(of) == 0 {
		return ""
	}
	return "removed from the Allow-list of " + strings.Join(of, " and of ")
}

// admission is a route or OIDC client that admits a User: directly, and through
// which of their Groups.
type admission struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Enabled bool     `json:"enabled"`
	Direct  bool     `json:"direct"`
	Groups  []string `json:"groups"`
}

// clientAdmission is one of an OIDC client.
type clientAdmission struct {
	admission
	// AnyUser: the client is open to any User.
	AnyUser bool `json:"any_user"`
}

// routesAllowing lists the Restricted routes whose Allow-list admits u.
func (s *Server) routesAllowing(ctx context.Context, u *store.User) ([]admission, error) {
	routes, err := s.Store.ListRoutes(ctx)
	if err != nil {
		return nil, err
	}
	out := []admission{}
	for _, rt := range routes {
		if rt.Auth == store.AuthRestricted && rt.Access().Admits(u) {
			direct, groups := rt.AllowList.Holds(u)
			out = append(out, admission{rt.ID, rt.Name, rt.Enabled, direct, groups})
		}
	}
	slices.SortStableFunc(out, func(a, b admission) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// clientsAdmitting lists the OIDC clients that admit u, those open to any User
// included.
func (s *Server) clientsAdmitting(ctx context.Context, u *store.User) ([]clientAdmission, error) {
	clients, err := s.Store.ListOIDCClients(ctx)
	if err != nil {
		return nil, err
	}
	out := []clientAdmission{}
	for _, c := range clients {
		if c.Admits(u) {
			direct, groups := c.AllowList.Holds(u)
			out = append(out, clientAdmission{admission{c.ID, c.Name, c.Enabled, direct, groups}, c.Auth != store.AuthRestricted})
		}
	}
	return out, nil
}
