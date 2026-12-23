package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

// The Hub of Visitors, people who are not signed in (docs/adr/0007). Authelia
// lets these endpoints through without a sign-in, and still passes on the name
// of a User who gave only their password: nothing here may depend on who asks.

// visitorsPrefix is the prefix of the Visitors routes, and of nothing else.
const visitorsPrefix = "/api/visitors/"

// visitorsIcon is the address of an icon, %d being the route's id. They all end
// with the same name: CrowdSec takes 40 names without a file extension, asked
// for within seconds, for a crawl, and a large Hub has more tiles than that.
const visitorsIcon = visitorsPrefix + "icons/%d/image"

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
	// Addresses of the uploaded images, empty for the defaults.
	Favicon    string `json:"favicon"`
	Logo       string `json:"logo"`
	Background string `json:"background"`
}

type visitorsTile struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	URL      string `json:"url"`
	Icon     string `json:"icon"` // its address, empty without one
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
	ir, err := s.visitorsIcons(r.Context())
	if err != nil {
		return err
	}
	image := func(address string) string {
		return strings.Replace(address, brandingPrefix, visitorsPrefix+"brand/", 1)
	}
	hub := visitorsHub{Title: rc.settings.HubTitle, Background: rc.settings.HubBackground, Tiles: []visitorsTile{},
		Brand: visitorsBrand{Name: b.Name, Accent: b.Accent, Favicon: image(b.Favicon), Logo: image(b.Logo), Background: image(b.Background)}}
	for _, rt := range routes {
		hub.Tiles = append(hub.Tiles, visitorsTile{ID: rt.ID, Title: rt.Hub.Title, Subtitle: rt.Hub.Subtitle, URL: tileURL(rt), Icon: ir.url(rt)})
	}
	return ok(w, hub)
}

// handleVisitorsIcon serves the icon of a tile of the Visitors' Hub. Any other
// route is answered as one that does not exist.
func (s *Server) handleVisitorsIcon(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	id, err := idParam(r)
	if err != nil {
		return store.ErrNotFound
	}
	rt, err := s.Store.GetRoute(r.Context(), id)
	if err != nil {
		return err
	}
	if !rt.OnVisitorsHub() {
		return store.ErrNotFound
	}
	ir, err := s.visitorsIcons(r.Context())
	if err != nil {
		return err
	}
	return ir.serve(w, rt)
}

func (s *Server) visitorsIcons(ctx context.Context) (*iconResolver, error) {
	return s.iconResolverFor(ctx, visitorsIcon, s.recent.list(s.listContainers))
}

// recentContainers is the list of containers Visitors' requests share: a page
// asks for many icons at once, and anyone may ask. An icon follows a change of
// container within visitorsListAge.
type recentContainers struct {
	mu   sync.Mutex
	at   time.Time
	last []docker.Container
}

const visitorsListAge = 5 * time.Second

func (c *recentContainers) list(find func(context.Context) []docker.Container) func(context.Context) []docker.Container {
	return func(ctx context.Context) []docker.Container {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.last == nil || time.Since(c.at) > visitorsListAge {
			// Not cut short by the Visitor who leaves: others wait for it.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			c.last, c.at = find(ctx), time.Now()
		}
		return c.last
	}
}
