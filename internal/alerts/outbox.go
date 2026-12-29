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

// again is how long after each failed try the next one comes: 1, 3, 7, 15, 30
// and 60 minutes after the first. Then what waits is dropped.
var again = []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 30 * time.Minute}

const (
	// brokenAfter is how long a Destination fails before it counts as broken.
	brokenAfter = time.Hour
	// remindEvery is the time between two reminders to a Destination.
	remindEvery = 24 * time.Hour
)

// NewsStore keeps what is still to be said over a restart.
type NewsStore interface {
	ListAlertNews(ctx context.Context) ([]store.AlertNews, error)
	ListDestinationStates(ctx context.Context) ([]store.DestinationState, error)
	ReplaceAlertNews(ctx context.Context, all []store.AlertNews, states []store.DestinationState) error
}

// Batch is what to tell one Destination now, in one message.
type Batch struct {
	Destination string
	// Changes hold the Alerts as they are now: Opened, also when it rose, Reminded
	// or Closed.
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
	// Failed: it is tried again for an hour.
	Failed
)

// Failure is why a Batch failed: the code of the refusal, 0 when there was no
// answer, and a code of Marineris's own when it is known.
type Failure struct {
	Status int
	Why    string
}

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
	news map[newsKey]*news
	// states are how the Destinations do; one without any has nothing to say of.
	states  map[string]*store.DestinationState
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

// Add notes what opened or rose, for the Destinations that to gives for it. What
// closed needs no note: Take sees it.
func (o *Outbox) Add(ctx context.Context, at time.Time, changes []Change, to func(store.Alert) []string) {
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
		for _, d := range to(c.Alert) {
			key := newsKey{d, c.Alert.ID}
			n := o.news[key]
			if n == nil {
				n = &news{AlertNews: store.AlertNews{Destination: d, AlertID: c.Alert.ID}}
				o.news[key] = n
			}
			if n.Event == "" || n.Tries > 0 {
				n.Since = at.UTC()
			}
			n.Event, n.Tries, n.RetryAt = store.NewsOpened, 0, nil
			n.version++
			o.unsaved = true
		}
	}
	o.save(ctx)
}

// Take gives what is to be said at that time: one Batch at most for each
// Destination, which gets no other until Done. used are the Destinations that can
// be told of something now, and to gives those of an open Alert, as it is now; what
// is for no such Destination is forgotten.
func (o *Outbox) Take(ctx context.Context, at time.Time, used []string, to func(store.Alert) []string) []Batch {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.load(ctx); err != nil {
		o.report(err)
		return nil
	}
	wants := func(d string, a store.Alert) bool {
		return slices.Contains(used, d) && (a.ClosedAt != nil || slices.Contains(to(a), d))
	}
	open, err := o.keeper.Open(ctx)
	if err != nil {
		o.report(err)
		return nil
	}
	o.redirect(open, to, wants)
	o.remind(at, used, open, wants)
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
		if n.due(at) {
			due[key.destination] = true
		}
	}
	o.settle(used)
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

// due tells whether it is time to say it. What is not due goes along with what is.
func (n *news) due(at time.Time) bool {
	if n.RetryAt == nil {
		return at.Sub(n.Since) >= together
	}
	// Further away than the longest wait: the clock was set back.
	return !at.Before(*n.RetryAt) || n.RetryAt.Sub(at) > again[len(again)-1]
}

// redirect gives what waits for a Destination that an open Alert no longer has,
// since its level went down or the settings changed, to those it has now. When
// somebody was told of the Alert, there is nothing to add.
func (o *Outbox) redirect(open []store.Alert, to func(store.Alert) []string, wants func(string, store.Alert) bool) {
	for _, a := range open {
		var since time.Time
		told, lost := false, false
		for key, n := range o.news {
			if key.alert != a.ID {
				continue
			}
			told = told || n.SentAt != nil
			if n.Event == "" || o.sending[key.destination] || wants(key.destination, a) {
				continue
			}
			if !lost || n.Since.Before(since) {
				since = n.Since
			}
			lost = true
		}
		if told || !lost {
			continue
		}
		for _, d := range to(a) {
			key := newsKey{d, a.ID}
			if o.news[key] == nil && wants(d, a) {
				o.news[key] = &news{AlertNews: store.AlertNews{Destination: d, AlertID: a.ID, Event: store.NewsOpened, Since: since}}
				o.unsaved = true
			}
		}
	}
}

// remind notes the open Alerts to recall: all those of a Destination, once a day,
// from a day after the oldest of what it was last told.
func (o *Outbox) remind(at time.Time, used []string, open []store.Alert, wants func(string, store.Alert) bool) {
	for _, d := range used {
		st := o.states[d]
		if o.sending[d] {
			continue
		}
		if st != nil && st.RemindedAt != nil {
			if since := at.Sub(*st.RemindedAt); since >= 0 && since < remindEvery {
				continue
			}
		}
		var ids []string
		late := false
		for _, a := range open {
			if a.Muted() || !wants(d, a) {
				continue
			}
			ids = append(ids, a.ID)
			told := a.OpenedAt
			if n := o.news[newsKey{d, a.ID}]; n != nil && n.SentAt != nil {
				told = *n.SentAt
			}
			late = late || at.Sub(told) >= remindEvery
		}
		if !late {
			continue
		}
		for _, id := range ids {
			key := newsKey{d, id}
			n := o.news[key]
			if n == nil {
				n = &news{AlertNews: store.AlertNews{Destination: d, AlertID: id}}
				o.news[key] = n
			}
			if n.Event == "" {
				n.Event, n.Since = store.NewsReminder, at.Add(-together).UTC()
			}
		}
		now := at.UTC()
		o.state(d).RemindedAt, o.unsaved = &now, true
	}
}

// settle forgets how the Destinations that are not used did, and that one fails
// once nothing is being tried again.
func (o *Outbox) settle(used []string) {
	retried := map[string]bool{}
	for key, n := range o.news {
		if n.Tries > 0 {
			retried[key.destination] = true
		}
	}
	for d, st := range o.states {
		switch {
		case o.sending[d]:
		case !slices.Contains(used, d):
			delete(o.states, d)
			o.unsaved = true
		case st.FailingSince != nil && !retried[d]:
			st.FailingSince, o.unsaved = nil, true
		}
	}
}

func (o *Outbox) state(d string) *store.DestinationState {
	if o.states[d] == nil {
		o.states[d] = &store.DestinationState{Destination: d}
	}
	return o.states[d]
}

// Broken returns the Destinations that fail for an hour, until something gets
// through or nothing uses them.
func (o *Outbox) Broken(ctx context.Context) ([]store.DestinationState, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.load(ctx); err != nil {
		o.report(err)
		return nil, err
	}
	var out []store.DestinationState
	for _, st := range o.states {
		if st.Broken {
			out = append(out, *st)
		}
	}
	return out, nil
}

// Works says that something got through to a Destination, a test included. What
// failed before is said now.
func (o *Outbox) Works(ctx context.Context, destination string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.load(ctx); err != nil {
		o.report(err)
		return
	}
	if st := o.states[destination]; st != nil && (st.Broken || st.FailingSince != nil) {
		st.FailingSince, st.Broken, st.Status, st.Why = nil, false, 0, ""
		o.unsaved = true
	}
	for key, n := range o.news {
		if key.destination == destination && n.Tries > 0 {
			n.Tries, n.RetryAt, o.unsaved = 0, nil, true
		}
	}
	o.save(ctx)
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
		// To who was told of it, its end is something new, tried for an hour of its own.
		// To another it is the same, told late.
		if fresh := n.Event != store.NewsResolved && n.Tries > 0 && n.SentAt != nil; n.Event == "" || fresh {
			n.Since, n.Tries, n.RetryAt = at.UTC(), 0, nil
		}
		if n.Event != store.NewsResolved {
			n.Event, o.unsaved = store.NewsResolved, true
		}
		return Closed, true
	}
	switch {
	case n.Event == "":
		return "", false
	case !wants(key.destination, a), a.Muted() && n.Event == store.NewsReminder:
		o.said(key, n)
		return "", false
	case a.Muted():
		// What waits is said if it is unmuted, as something new.
		if n.Tries > 0 {
			n.Tries, n.RetryAt, o.unsaved = 0, nil, true
		}
		return "", false
	case n.Event == store.NewsReminder:
		return Reminded, true
	}
	age := at.Sub(a.OpenedAt)
	tooYoung := age >= 0 && age < hold
	return Opened, !tooYoung
}

// Done says what became of a Batch, and why when it failed.
func (o *Outbox) Done(ctx context.Context, b Batch, outcome Outcome, why Failure) {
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
		switch {
		case n.version != version:
		case outcome == Sent:
			o.said(key, n)
		case n.due(b.at):
			o.failed(key, n, b.at)
		}
	}
	if outcome == Failed {
		st := o.state(b.Destination)
		if st.FailingSince == nil || st.FailingSince.After(b.at) {
			st.FailingSince = &b.at
		}
		st.Broken = st.Broken || b.at.Sub(*st.FailingSince) >= brokenAfter
		st.Status, st.Why, o.unsaved = why.Status, why.Why, true
	}
	o.save(ctx)
}

// failed puts off what waits to the next try, or drops it after the last one.
func (o *Outbox) failed(key newsKey, n *news, at time.Time) {
	if n.Tries == len(again) {
		o.said(key, n)
		return
	}
	next := at.Add(again[n.Tries])
	n.Tries, n.RetryAt, o.unsaved = n.Tries+1, &next, true
}

// said: nothing waits any more. What a Destination never heard of, or heard the
// end of, is forgotten.
func (o *Outbox) said(key newsKey, n *news) {
	if n.SentAt == nil || n.Event == store.NewsResolved {
		o.forget(key)
		return
	}
	n.Event, n.Tries, n.RetryAt, o.unsaved = "", 0, nil, true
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
	states, err := o.store.ListDestinationStates(ctx)
	if err != nil {
		return err
	}
	o.states = map[string]*store.DestinationState{}
	for _, st := range states {
		o.states[st.Destination] = &st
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
	states := make([]store.DestinationState, 0, len(o.states))
	for _, st := range o.states {
		states = append(states, *st)
	}
	err := o.store.ReplaceAlertNews(context.WithoutCancel(ctx), all, states)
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
