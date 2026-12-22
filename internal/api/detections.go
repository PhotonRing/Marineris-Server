package api

import (
	"cmp"
	"context"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/crowdsec"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/validate"
)

const (
	// CrowdSec keeps its alerts this long, and this many.
	detectionsAge = 7 * 24 * time.Hour
	detectionsMax = 5000

	detectionsPerPage = 50
	// targetsShown is how many routes and hosts a line names.
	targetsShown = 3
)

// detectionCache holds what CrowdSec noticed, in memory only: CrowdSec has no
// pages, and its whole list may take 50 MB and some seconds. Between two full
// readings only what is new is asked for.
type detectionCache struct {
	// turn holds the alerts; taking it is the right to read or replace them.
	turn chan knownAlerts
	// fresh is how long an answer is used without asking CrowdSec again.
	fresh time.Duration
	// whole is how long until everything is read again, for what was deleted
	// in CrowdSec meanwhile.
	whole time.Duration
	// batch is how many alerts are asked for at once.
	batch int
}

type knownAlerts struct {
	list        []*knownAlert // newest first, as CrowdSec sorts them
	asked, full time.Time
}

func newDetectionCache() *detectionCache {
	c := &detectionCache{turn: make(chan knownAlerts, 1), fresh: 5 * time.Second, whole: time.Hour, batch: 200}
	c.turn <- knownAlerts{}
	return c
}

// knownAlert is what is kept of an alert: a Detection, or one that is not and
// only marks its place.
type knownAlert struct {
	id        int64
	at        time.Time
	detection bool

	scenario         string
	address          string // as CrowdSec writes it
	where            validate.AddressRange
	country, network string
	banned           bool
	requests         int
	aims             []aim
}

// aim is a host and path asked for. Both come from the request.
type aim struct{ host, path string }

// isDetection tells what CrowdSec noticed itself from a manual Ban, whoever
// made it, and from a downloaded list.
func isDetection(a *crowdsec.Alert) bool {
	return (a.Kind == crowdsec.KindDetection || a.Kind == "") &&
		!slices.ContainsFunc(a.Decisions, func(d crowdsec.Decision) bool { return d.Origin != crowdsec.OriginDetection })
}

// cut keeps the first bytes of a text, without holding the rest in memory.
func cut(s string, length int) string { return strings.Clone(s[:min(len(s), length)]) }

func keep(a *crowdsec.Alert) *knownAlert {
	k := &knownAlert{id: a.ID, at: a.CreatedAt, detection: isDetection(a)}
	if !k.detection {
		return k
	}
	k.scenario, k.address, k.requests = cut(a.Scenario, 200), cut(a.Source.Value, 100), a.EventsCount
	k.country, k.network = cut(a.Source.Country, 10), cut(a.Source.Network, 200)
	k.where, _ = validate.ParseAddressRange(k.address)
	k.banned = slices.ContainsFunc(a.Decisions, func(d crowdsec.Decision) bool { return d.Type == "ban" && !d.Simulated })
	for _, e := range a.Events {
		// Longer than any host and any path of a route: neither can be cut
		// into one that matches.
		to := aim{cut(e.Get(crowdsec.MetaHost), 300), cut(askedPath(e.Get(crowdsec.MetaPath)), 200)}
		if to.host != "" && !slices.Contains(k.aims, to) {
			k.aims = append(k.aims, to)
		}
	}
	return k
}

// askedPath is the path of a request as Caddy compares it with a route's:
// decoded, cleaned, whatever its case.
func askedPath(uri string) string {
	p, _, _ := strings.Cut(uri, "?")
	if u, err := url.ParseRequestURI(uri); err == nil {
		p = u.Path
	}
	return strings.ToLower(path.Clean("/" + p))
}

// alerts returns what CrowdSec holds, newest first. It asks CrowdSec only for
// what is new since the last time, and nothing right after it.
func (c *detectionCache) alerts(ctx context.Context, cs CrowdSecAPI) ([]*knownAlert, error) {
	var known knownAlerts
	select {
	case known = <-c.turn:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { c.turn <- known }()
	now := time.Now()
	if !known.asked.IsZero() && now.Sub(known.asked) < c.fresh {
		return known.list, nil
	}
	old := known.list
	if now.Sub(known.full) >= c.whole {
		old = nil
	}
	// To the end even if this caller leaves: the next one finds it done.
	list, all, err := c.read(context.WithoutCancel(ctx), cs, old)
	if err != nil {
		return nil, err
	}
	known.list, known.asked = list, time.Now()
	if all {
		known.full = known.asked
	}
	return known.list, nil
}

// read asks for the newest alerts, batch after batch, until it meets one that
// is in old, and adds the rest of old. It tells whether it read them all.
func (c *detectionCache) read(ctx context.Context, cs CrowdSecAPI, old []*knownAlert) (list []*knownAlert, all bool, err error) {
	place := make(map[int64]int, len(old))
	for i, k := range old {
		place[k.id] = i
	}
	read := map[int64]bool{}
	f := crowdsec.AlertFilter{Limit: c.batch}
	for {
		batch, err := cs.Alerts(ctx, f)
		if err != nil {
			return nil, false, err
		}
		added := false
		for i := range batch {
			if !read[batch[i].ID] {
				read[batch[i].ID] = true
				added = true
				list = append(list, keep(&batch[i]))
			}
		}
		if len(batch) < f.Limit || len(list) >= detectionsMax {
			return list[:min(len(list), detectionsMax)], true, nil
		}
		last := batch[len(batch)-1]
		if time.Since(last.CreatedAt) > detectionsAge {
			return list, true, nil
		}
		// The same date too: the IDs start again with a new database.
		if i, known := place[last.ID]; known && old[i].at.Equal(last.CreatedAt) {
			list = append(list, old[i+1:]...)
			return list[:min(len(list), detectionsMax)], false, nil
		}
		if !added {
			f.Limit *= 2 // more alerts in the same second than a batch holds
		}
		// CrowdSec gives dates without their fraction: some come twice.
		f.CreatedBefore = last.CreatedAt.Add(time.Second)
	}
}

// routeFinder finds the route a request was for.
type routeFinder map[string][]*store.Route // by host, the longest path first

func newRouteFinder(routes []*store.Route) routeFinder {
	f := routeFinder{}
	for _, rt := range routes {
		f[rt.Host] = append(f[rt.Host], rt)
	}
	for _, of := range f {
		slices.SortStableFunc(of, func(a, b *store.Route) int { return cmp.Compare(len(b.PathPrefix), len(a.PathPrefix)) })
	}
	return f
}

// find returns the route at a host and path, turned off or not: it may have
// been on at the time. Nil when there is none.
func (f routeFinder) find(to aim) *store.Route {
	host := to.host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	for _, rt := range f[strings.TrimSuffix(strings.ToLower(host), ".")] {
		if strings.HasPrefix(to.path+"/", strings.ToLower(rt.PathPrefix)+"/") {
			return rt
		}
	}
	return nil
}

// aimsAt tells whether a request of the Detection was for the route.
func (f routeFinder) aimsAt(k *knownAlert, id int64) bool {
	return slices.ContainsFunc(k.aims, func(to aim) bool {
		rt := f.find(to)
		return rt != nil && rt.ID == id
	})
}

// detectionView is a line of the list. Everything in it is ready to be shown
// as text (plainText).
type detectionView struct {
	// ID is CrowdSec's own.
	ID int64     `json:"id"`
	At time.Time `json:"at"`
	// Address is an address or a range, in its canonical form.
	Address string `json:"address"`
	// Country (two letters) and Network are empty when unknown.
	Country   string `json:"country"`
	Network   string `json:"network"`
	Behaviour string `json:"behaviour"`
	// Targets are the first routes and hosts aimed at, of TargetCount.
	Targets     []targetView `json:"targets"`
	TargetCount int          `json:"target_count"`
	BanFollowed bool         `json:"ban_followed"`
	Requests    int          `json:"requests"`
}

// targetView is a route, or a host without one (no RouteID).
type targetView struct {
	RouteID int64  `json:"route_id,omitempty"`
	Name    string `json:"name,omitempty"`
	Host    string `json:"host"`
}

func (f routeFinder) view(k *knownAlert) detectionView {
	v := detectionView{ID: k.id, At: k.at, Address: k.where.String(), Network: plainText(k.network, shownNetwork), Behaviour: behaviour(k.scenario),
		BanFollowed: k.banned, Requests: k.requests}
	if v.Address == "" {
		v.Address = plainText(k.address, shownHost)
	}
	if len(k.country) == 2 && strings.Trim(k.country, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" {
		v.Country = k.country
	}
	targets := []targetView{}
	for _, to := range k.aims {
		t := targetView{Host: plainText(to.host, shownHost)}
		if rt := f.find(to); rt != nil {
			t = targetView{RouteID: rt.ID, Name: rt.Name, Host: rt.Host + rt.PathPrefix}
		}
		if !slices.Contains(targets, t) {
			targets = append(targets, t)
		}
	}
	v.Targets, v.TargetCount = targets[:min(len(targets), targetsShown)], len(targets)
	return v
}

// handleDetectionList gives one page of the Detections, newest first: those of
// an address or range, and of a route, when asked.
func (s *Server) handleDetectionList(w http.ResponseWriter, r *http.Request, _ *reqCtx) error {
	q := r.URL.Query()
	var where validate.AddressRange
	if typed := strings.TrimSpace(q.Get("address")); typed != "" {
		var err error
		if where, err = validate.ParseAddressRange(typed); err != nil {
			return fieldError("address", err.Error())
		}
	}
	page := 1
	if v := q.Get("page"); v != "" {
		var err error
		if page, err = strconv.Atoi(v); err != nil || page < 1 {
			return fieldError("page", "must be a number from 1")
		}
	}
	routes, err := s.Store.ListRoutes(r.Context())
	if err != nil {
		return err
	}
	var route int64
	if v := q.Get("route"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || !slices.ContainsFunc(routes, func(rt *store.Route) bool { return rt.ID == id }) {
			return fieldError("route", "does not exist")
		}
		route = id
	}
	alerts, err := s.detections.alerts(r.Context(), s.CrowdSec)
	if err != nil {
		return s.failedCrowdSec(err)
	}

	finder := newRouteFinder(routes)
	oldest := time.Now().Add(-detectionsAge)
	var found []*knownAlert
	for _, k := range alerts {
		if k.detection && k.at.After(oldest) && (where == validate.AddressRange{} || k.where.Overlaps(where)) &&
			(route == 0 || finder.aimsAt(k, route)) {
			found = append(found, k)
		}
	}
	// A page that is no more is the last one.
	pages := max(1, (len(found)+detectionsPerPage-1)/detectionsPerPage)
	page = min(page, pages)
	first := (page - 1) * detectionsPerPage
	out := []detectionView{}
	for _, k := range found[first:min(first+detectionsPerPage, len(found))] {
		out = append(out, finder.view(k))
	}
	return ok(w, map[string]any{"detections": out, "total": len(found), "page": page, "pages": pages})
}
