package api

import (
	"context"
	"net/http"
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

// visitorsIcon is the address of an icon, as hubIcon is for Users.
const visitorsIcon = visitorsPrefix + "icons/%d/image"

// visitorsBrandImages is where they get the images of the brand from.
const visitorsBrandImages = visitorsPrefix + "brand/"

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
	b, err := s.brand(r.Context(), rc.settings, visitorsBrandImages)
	if err != nil {
		return err
	}
	ir, err := s.visitorsIcons(r.Context())
	if err != nil {
		return err
	}
	hub := visitorsHub{Title: rc.settings.HubTitle, Background: rc.settings.HubBackground, Tiles: []visitorsTile{},
		Brand: visitorsBrand{Name: b.Name, Accent: b.Accent, Favicon: b.Favicon, Logo: b.Logo, Background: b.Background}}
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
	return s.iconResolverFor(ctx, visitorsIcon, func(ctx context.Context) []docker.Container {
		return s.recent.list(ctx, s.askContainers)
	})
}

// recentContainers is the list of containers Visitors' requests share: a page
// asks for many icons at once, and anyone may ask. Docker gets one question at
// a time, and none within visitorsListAge of its last answer, a failure
// included: the list before it is then kept.
type recentContainers struct {
	mu       sync.Mutex
	last     []docker.Container
	answered time.Time     // when Docker last answered or failed
	asked    time.Time     // when the question under way was asked
	pending  chan struct{} // closed when it is over, nil without one
}

const (
	visitorsListAge = 5 * time.Second
	// visitorsListWait is how long after a question requests wait for its
	// answer, then do with the list before it.
	visitorsListWait = 2 * time.Second
	// visitorsListTimeout ends a question Docker does not answer.
	visitorsListTimeout = 10 * time.Second
)

func (c *recentContainers) list(ctx context.Context, ask func(context.Context) ([]docker.Container, error)) []docker.Container {
	c.mu.Lock()
	if c.pending == nil && (c.answered.IsZero() || time.Since(c.answered) >= visitorsListAge) {
		c.pending, c.asked = make(chan struct{}), time.Now()
		// Not cut short by the Visitor who leaves: others wait for it.
		go c.refresh(context.WithoutCancel(ctx), ask)
	}
	last, pending, until := c.last, c.pending, c.asked.Add(visitorsListWait)
	c.mu.Unlock()
	if pending == nil {
		return last
	}
	ctx, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	select {
	case <-pending:
	case <-ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

// refresh asks Docker the question list has marked as pending.
func (c *recentContainers) refresh(ctx context.Context, ask func(context.Context) ([]docker.Container, error)) {
	ctx, cancel := context.WithTimeout(ctx, visitorsListTimeout)
	defer cancel()
	cs, err := ask(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		c.last = cs
	}
	c.answered = time.Now()
	close(c.pending)
	c.pending = nil
}
