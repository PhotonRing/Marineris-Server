package api

import (
	"net/http"

	"github.com/photonring/marineris-server/internal/store"
)

// The Hub of Visitors, people who are not signed in (docs/adr/0007). Authelia
// lets these endpoints through without a sign-in, and still passes on the name
// of a User who gave only their password: nothing here may depend on who asks.

// visitorsPrefix is the prefix of the Visitors routes, and of nothing else.
const visitorsPrefix = "/api/visitors/"

// serveVisitors guards a Visitors route. The setting is read on every request:
// closing the Hub does not wait for Authelia. While it is closed, the endpoints
// do not exist.
func (s *Server) serveVisitors(w http.ResponseWriter, r *http.Request, rc *reqCtx, rt Route) error {
	if !rc.settings.SetupComplete || !rc.settings.HubOpenToVisitors {
		return store.ErrNotFound
	}
	return rt.Handler(w, r, rc)
}

// visitorsHub is all a Visitor is told: a field added here is published.
type visitorsHub struct {
	Title      string         `json:"title"`
	Background bool           `json:"background"`
	Brand      visitorsBrand  `json:"brand"`
	Tiles      []visitorsTile `json:"tiles"`
}

type visitorsBrand struct {
	Name   string `json:"name"`
	Accent string `json:"accent"`
}

type visitorsTile struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	URL      string `json:"url"`
}

func (s *Server) handleVisitorsHub(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	routes, err := s.hubRoutes(r.Context(), (*store.Route).OnVisitorsHub)
	if err != nil {
		return err
	}
	b, err := s.brand(r.Context(), rc.settings)
	if err != nil {
		return err
	}
	hub := visitorsHub{Title: rc.settings.HubTitle, Background: rc.settings.HubBackground,
		Brand: visitorsBrand{Name: b.Name, Accent: b.Accent}, Tiles: []visitorsTile{}}
	for _, rt := range routes {
		hub.Tiles = append(hub.Tiles, visitorsTile{ID: rt.ID, Title: rt.Hub.Title, Subtitle: rt.Hub.Subtitle, URL: tileURL(rt)})
	}
	return ok(w, hub)
}
