package alerts

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

// together is how long what changes is gathered for: one message says it all, and
// a Destination gets no more than one in that time.
const together = time.Minute

// NewsStore keeps what is still to be said over a restart.
type NewsStore interface {
	ListAlertNews(ctx context.Context) ([]store.AlertNews, error)
	ReplaceAlertNews(ctx context.Context, all []store.AlertNews) error
}

// Batch is what to tell one Destination now, in one message.
type Batch struct {
	Destination string
	// Changes hold the Alerts as they are now. One that is not closed has Opened,
	// also when it rose.
	Changes []Change

	at       time.Time
	versions map[newsKey]int
}

// Outcome is what became of a Batch.
type Outcome int

const (
	// Interrupted: Marineris is stopping. The same is said after the restart.
	Interrupted Outcome = iota
	// Sent: the Destination has it.
	Sent
	// Failed: it is not tried again.
	Failed
)

type newsKey struct{ destination, alert string }

type news struct {
	store.AlertNews
	// version tells whether something was added while a Batch was on its way.
	version int
}

// Outbox knows what is still to be said of the Alerts, for each Destination. How
// it is written and sent is the business of others. As in a Keeper, what is in
// memory counts.
type Outbox struct {
	store  NewsStore
	keeper *Keeper
	// holds is how old an Alert has to be before anything is said of it.
	holds func(store.Alert) time.Duration
	log   *slog.Logger

	mu sync.Mutex
	// news is nil until it is read from the store.
	news    map[newsKey]*news
	unsaved bool
	failing bool
	// sending are the Destinations with a Batch on its way; last, when each was
	// last given one.
	sending map[string]bool
	last    map[string]time.Time
}

// NewOutbox reads nothing yet.
func NewOutbox(s NewsStore, k *Keeper, holds func(store.Alert) time.Duration, log *slog.Logger) *Outbox {
	return &Outbox{store: s, keeper: k, holds: holds, log: log, sending: map[string]bool{}, last: map[string]time.Time{}}
}

// Add notes what opened or rose, for the Destinations of its level. What closed
// needs no note: Take sees it.
func (o *Outbox) Add(ctx context.Context, at time.Time, changes []Change, to func(level string) []string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.load(ctx); err != nil {
		o.report(err)
		return
	}
	for _, c := range changes {
		if c.Event == Closed {
			continue
		}
		for _, d := range to(c.Alert.Level) {
			key := newsKey{d, c.Alert.ID}
			n := o.news[key]
			if n == nil {
				n = &news{AlertNews: store.AlertNews{Destination: d, AlertID: c.Alert.ID}}
				o.news[key] = n
			}
			if n.Event == "" {
				n.Since = at.UTC()
			}
			n.Event = store.NewsOpened
			n.version++
			o.unsaved = true
		}
	}
	o.save(ctx)
}

// Take gives what is to be said at that time: one Batch at most for each
// Destination, which gets no other until Done. wants tells whether a Destination
// is to be told of an Alert, as both are now; what it does not want is forgotten.
func (o *Outbox) Take(ctx context.Context, at time.Time, wants func(destination string, a store.Alert) bool) []Batch {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.load(ctx); err != nil {
		o.report(err)
		return nil
	}
	batches, due := map[string]*Batch{}, map[string]bool{}
	for key, n := range o.news {
		if o.sending[key.destination] {
			continue
		}
		a, err := o.keeper.find(ctx, key.alert)
		if errors.Is(err, store.ErrNotFound) {
			o.forget(key)
			continue
		}
		if err != nil {
			o.report(err)
			return nil
		}
		event, say := o.says(at, key, n, a, wants)
		if !say {
			continue
		}
		b := batches[key.destination]
		if b == nil {
			b = &Batch{Destination: key.destination, at: at.UTC(), versions: map[newsKey]int{}}
			batches[key.destination] = b
		}
		b.Changes = append(b.Changes, Change{event, a})
		b.versions[key] = n.version
		if at.Sub(n.Since) >= together {
			due[key.destination] = true
		}
	}
	o.save(ctx)
	var out []Batch
	for d, b := range batches {
		since := at.Sub(o.last[d])
		if !due[d] || since >= 0 && since < together {
			continue
		}
		o.sending[d], o.last[d] = true, at
		slices.SortFunc(b.Changes, func(x, y Change) int {
			return cmp.Or(x.Alert.OpenedAt.Compare(y.Alert.OpenedAt), strings.Compare(x.Alert.ID, y.Alert.ID))
		})
		out = append(out, *b)
	}
	return out
}

// says tells whether there is something to say of an Alert now, and what.
func (o *Outbox) says(at time.Time, key newsKey, n *news, a store.Alert, wants func(string, store.Alert) bool) (Event, bool) {
	if n.Since.After(at) { // the clock was set back
		n.Since, o.unsaved = at.UTC(), true
	}
	hold := o.holds(a)
	if a.ClosedAt != nil {
		unwanted := a.ClosedWhy == store.ClosedTypeOff || a.ClosedWhy == store.ClosedLeftOut
		tooShort := n.SentAt == nil && a.ClosedAt.Sub(a.OpenedAt) < hold
		if unwanted || tooShort || a.Muted() || !wants(key.destination, a) {
			o.forget(key)
			return "", false
		}
		if n.Event == "" {
			n.Since = at.UTC()
		}
		if n.Event != store.NewsResolved {
			n.Event, o.unsaved = store.NewsResolved, true
		}
		return Closed, true
	}
	switch {
	case n.Event == "":
		return "", false
	case !wants(key.destination, a):
		o.said(key, n)
		return "", false
	}
	age := at.Sub(a.OpenedAt)
	tooYoung := age >= 0 && age < hold
	// What waits about a muted Alert is said if it is unmuted.
	return Opened, !a.Muted() && !tooYoung
}

// Done says what became of a Batch.
func (o *Outbox) Done(ctx context.Context, b Batch, outcome Outcome) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.sending, b.Destination)
	if outcome == Interrupted {
		return
	}
	for key, version := range b.versions {
		n := o.news[key]
		if n == nil {
			continue
		}
		if outcome == Sent {
			n.SentAt, o.unsaved = &b.at, true
		}
		if n.version == version {
			o.said(key, n)
		}
	}
	o.save(ctx)
}

// said: nothing waits any more. What a Destination never heard of, or heard the
// end of, is forgotten.
func (o *Outbox) said(key newsKey, n *news) {
	if n.SentAt == nil || n.Event == store.NewsResolved {
		o.forget(key)
		return
	}
	n.Event, o.unsaved = "", true
}

func (o *Outbox) forget(key newsKey) {
	delete(o.news, key)
	o.unsaved = true
}

func (o *Outbox) load(ctx context.Context) error {
	if o.news != nil {
		return nil
	}
	list, err := o.store.ListAlertNews(ctx)
	if err != nil {
		return err
	}
	o.news = map[newsKey]*news{}
	for _, n := range list {
		o.news[newsKey{n.Destination, n.AlertID}] = &news{AlertNews: n}
	}
	return nil
}

// save writes all of it: a few rows. What fails is tried again the next time.
func (o *Outbox) save(ctx context.Context) {
	if !o.unsaved {
		return
	}
	all := make([]store.AlertNews, 0, len(o.news))
	for _, n := range o.news {
		all = append(all, n.AlertNews)
	}
	err := o.store.ReplaceAlertNews(context.WithoutCancel(ctx), all)
	o.unsaved = err != nil
	o.report(err)
}

// report logs a failure once, until the store works again.
func (o *Outbox) report(err error) {
	switch {
	case err != nil && !o.failing:
		o.log.Error("what is to be sent of the Alerts cannot be read or written in the database", "err", err)
	case err == nil && o.failing:
		o.log.Info("what is to be sent of the Alerts is written in the database again")
	}
	o.failing = err != nil
}
