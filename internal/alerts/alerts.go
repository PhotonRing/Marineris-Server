// Package alerts owns the Alerts: told what is wrong at a time, it opens them,
// changes their level and closes them. How the problems are found, and what is
// said of an Alert, is the business of others: it knows neither Docker nor HTTP.
package alerts

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

// Finding is the state of one subject at the time of a round.
type Finding struct {
	Subject string
	// Unread: nothing is known of it this time. Its Alert stays as it is.
	Unread bool

	Type string
	// Level opens an Alert, or raises it; "" when nothing is wrong.
	Level string
	// Holds is the level an open Alert does not go below, so that a figure
	// that wavers around a threshold is one Alert. It opens nothing.
	Holds string
	// After is how long it has to have been wrong, round after round, before an
	// Alert opens.
	After   time.Duration
	Figures store.AlertFigures
}

// Found is what a round found, by kind of subject. A kind that is there is
// complete: a subject missing from it is gone, and its Alert closes. A kind that
// is not there was not looked at, and its Alerts stay as they are.
type Found map[string][]Finding

// Event is what happened to an Alert.
type Event string

// A level that goes down is no Event: only the Alert changes.
const (
	Opened Event = "opened"
	Rose   Event = "rose"
	Closed Event = "closed"
	// Reminded: it is still open. Only an Outbox says so.
	Reminded Event = "reminded"
)

// Change is an Alert that opened, rose to a higher level or closed.
type Change struct {
	Event Event
	Alert store.Alert
}

// Store keeps the Alerts over a restart.
type Store interface {
	OpenAlerts(ctx context.Context) ([]store.Alert, error)
	SaveAlerts(ctx context.Context, alerts []store.Alert) error
	DeleteAlertsClosedBefore(ctx context.Context, at time.Time) error
	GetAlert(ctx context.Context, id string) (store.Alert, error)
}

// ErrNotOpen: the Alert closed meanwhile, or never was.
var ErrNotOpen = errors.New("this Alert is no longer open")

// kept is how long an Alert stays in the history once it is closed. The history
// is cleaned every hour.
const (
	kept     = 90 * 24 * time.Hour
	cleaning = time.Hour
)

type subject struct{ kind, name string }

// Keeper has the Alerts. What it holds in memory counts: a database that cannot
// be written does not stop it.
type Keeper struct {
	store Store
	log   *slog.Logger

	mu sync.Mutex
	// open are the open Alerts; nil until they are read from the store.
	open map[subject]store.Alert
	// wrong is since when the subjects whose Alert waits (Finding.After) are.
	wrong map[subject]time.Time
	// unsaved are those the store does not have as they are, by ID.
	unsaved map[string]store.Alert
	// failing: the store could not be used the last time.
	failing bool
	// cleaned is when the history last was.
	cleaned time.Time
}

// New reads nothing yet: the open Alerts are read when they are first needed.
func New(s Store, log *slog.Logger) *Keeper {
	return &Keeper{store: s, log: log, wrong: map[subject]time.Time{}, unsaved: map[string]store.Alert{}}
}

// Round brings the Alerts to what was found at that time, and tells what changed.
func (k *Keeper) Round(ctx context.Context, at time.Time, found Found) []Change {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(ctx); err != nil {
		k.report(err)
		return nil
	}
	at = at.UTC().Truncate(time.Second)
	var changes []Change
	for _, kind := range slices.Sorted(maps.Keys(found)) {
		there := map[string]bool{}
		for _, f := range found[kind] {
			there[f.Subject] = true
			if !f.Unread {
				changes = append(changes, k.settle(at, kind, f)...)
			}
		}
		for s := range k.open {
			if s.kind == kind && !there[s.name] {
				changes = append(changes, k.settle(at, kind, Finding{Subject: s.name})...)
			}
		}
		maps.DeleteFunc(k.wrong, func(s subject, _ time.Time) bool { return s.kind == kind && !there[s.name] })
	}
	k.save(ctx)
	k.clean(ctx, at)
	return changes
}

// settle brings the Alert of one subject to what was found of it.
func (k *Keeper) settle(at time.Time, kind string, f Finding) []Change {
	s := subject{kind, f.Subject}
	a, open := k.open[s]
	level := f.Level
	if open {
		level = higher(level, lower(a.Level, f.Holds))
	}
	before := a
	if !open && k.waits(at, s, f) {
		return nil
	}
	switch {
	case !open && level == "":
		return nil
	case !open:
		a = store.Alert{ID: rand.Text(), Kind: kind, Subject: f.Subject, Type: f.Type, Level: level, Figures: f.Figures, OpenedAt: at}
	case level == "":
		return []Change{k.close(s, at, store.ClosedEnded, "")}
	default:
		a.Type, a.Level, a.Figures = f.Type, level, f.Figures
	}
	if a == before {
		return nil
	}
	k.unsaved[a.ID] = a
	k.open[s] = a
	switch {
	case !open:
		return []Change{{Opened, a}}
	case severity(a.Level) > severity(before.Level):
		return []Change{{Rose, a}}
	}
	return nil
}

// close ends an open Alert. The next one of its subject is another, not muted.
func (k *Keeper) close(s subject, at time.Time, why, by string) Change {
	a := k.open[s]
	a.ClosedAt, a.ClosedWhy, a.ClosedBy = &at, why, by
	delete(k.open, s)
	k.unsaved[a.ID] = a
	return Change{Closed, a}
}

// Close closes the open Alerts that which chooses, whatever the rounds find, and
// tells which ones. why is one of the Closed codes of the store; by is the User
// who closed them by hand, or "". A problem that a later round still finds opens
// a new one.
func (k *Keeper) Close(ctx context.Context, at time.Time, why, by string, which func(store.Alert) bool) []Change {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(ctx); err != nil {
		k.report(err)
		return nil
	}
	at = at.UTC().Truncate(time.Second)
	var changes []Change
	for s, a := range maps.Clone(k.open) {
		if which(a) {
			changes = append(changes, k.close(s, at, why, by))
		}
	}
	k.save(ctx)
	return changes
}

// Mute silences an open Alert until it closes, and tells whether it was not yet:
// it stays that of who muted it first.
func (k *Keeper) Mute(ctx context.Context, at time.Time, id, by string) (store.Alert, bool, error) {
	at = at.UTC().Truncate(time.Second)
	return k.setMuted(ctx, id, &at, by)
}

// Unmute ends that, and tells whether the Alert was muted.
func (k *Keeper) Unmute(ctx context.Context, id string) (store.Alert, bool, error) {
	return k.setMuted(ctx, id, nil, "")
}

func (k *Keeper) setMuted(ctx context.Context, id string, at *time.Time, by string) (store.Alert, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(ctx); err != nil {
		return store.Alert{}, false, err
	}
	for s, a := range k.open {
		if a.ID != id {
			continue
		}
		if a.Muted() == (at != nil) {
			return a, false, nil
		}
		a.MutedAt, a.MutedBy = at, by
		k.open[s], k.unsaved[a.ID] = a, a
		k.save(ctx)
		return a, true, nil
	}
	return store.Alert{}, false, ErrNotOpen
}

// waits tells whether a subject without an Alert has not been wrong for long
// enough to have one.
func (k *Keeper) waits(at time.Time, s subject, f Finding) bool {
	since, known := k.wrong[s]
	if !known || since.After(at) { // the clock was set back
		since = at
	}
	if f.Level == "" || at.Sub(since) >= f.After {
		delete(k.wrong, s)
		return false
	}
	k.wrong[s] = since
	return true
}

// RenameStack makes the open Alerts of a stack follow its new name. Their
// subject is its name, or begins with it and a "/".
func (k *Keeper) RenameStack(ctx context.Context, from, to string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(ctx); err != nil {
		k.report(err)
		return
	}
	for s, a := range maps.Clone(k.open) {
		if a.Figures.Stack != from {
			continue
		}
		a.Figures.Stack = to
		if rest, ok := strings.CutPrefix(a.Subject, from); ok && (rest == "" || rest[0] == '/') {
			a.Subject = to + rest
		}
		delete(k.open, s)
		k.open[subject{a.Kind, a.Subject}] = a
		k.unsaved[a.ID] = a
	}
	k.save(ctx)
}

// ForgetStack takes a deleted stack off its open Alerts, which keep its name: a
// later stack of that name has nothing to do with them.
func (k *Keeper) ForgetStack(ctx context.Context, name string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(ctx); err != nil {
		k.report(err)
		return
	}
	for s, a := range k.open {
		if a.Figures.Stack == name {
			a.Figures.Stack = ""
			k.open[s], k.unsaved[a.ID] = a, a
		}
	}
	k.save(ctx)
}

// Open returns the open Alerts: the critical first, then the latest.
func (k *Keeper) Open(ctx context.Context) ([]store.Alert, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(ctx); err != nil {
		return nil, err
	}
	return slices.SortedFunc(maps.Values(k.open), func(a, b store.Alert) int {
		return cmp.Or(severity(b.Level)-severity(a.Level), b.OpenedAt.Compare(a.OpenedAt), strings.Compare(a.Kind, b.Kind), strings.Compare(a.Subject, b.Subject))
	}), nil
}

// Count tells how many Alerts the bell shows, and how many of them are critical:
// not the muted ones.
func (k *Keeper) Count(ctx context.Context) (count, critical int, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(ctx); err != nil {
		return 0, 0, err
	}
	for _, a := range k.open {
		if a.Muted() {
			continue
		}
		count++
		if a.Level == store.AlertCritical {
			critical++
		}
	}
	return count, critical, nil
}

// find returns an Alert as it is now, open or closed; store.ErrNotFound when there
// is none.
func (k *Keeper) find(ctx context.Context, id string) (store.Alert, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(ctx); err != nil {
		return store.Alert{}, err
	}
	for _, a := range k.open {
		if a.ID == id {
			return a, nil
		}
	}
	if a, ok := k.unsaved[id]; ok {
		return a, nil
	}
	return k.store.GetAlert(ctx, id)
}

func (k *Keeper) load(ctx context.Context) error {
	if k.open != nil {
		return nil
	}
	list, err := k.store.OpenAlerts(ctx)
	if err != nil {
		return err
	}
	k.open = map[subject]store.Alert{}
	for _, a := range list {
		k.open[subject{a.Kind, a.Subject}] = a
	}
	return nil
}

// save writes what the store does not have yet. What fails is tried again at the
// next round.
func (k *Keeper) save(ctx context.Context) {
	if len(k.unsaved) == 0 {
		return
	}
	// A round cut short by the end of Marineris is kept too.
	err := k.store.SaveAlerts(context.WithoutCancel(ctx), slices.Collect(maps.Values(k.unsaved)))
	if err == nil {
		clear(k.unsaved)
	}
	k.report(err)
}

// clean deletes from the store what the history no longer keeps.
func (k *Keeper) clean(ctx context.Context, at time.Time) {
	if since := at.Sub(k.cleaned); since >= 0 && since < cleaning {
		return
	}
	err := k.store.DeleteAlertsClosedBefore(ctx, at.Add(-kept))
	if err == nil {
		k.cleaned = at
	}
	if err != nil || len(k.unsaved) == 0 {
		k.report(err)
	}
}

// report logs a failure once, until the store works again.
func (k *Keeper) report(err error) {
	switch {
	case err != nil && !k.failing:
		k.failing = true
		k.log.Error("the Alerts cannot be read or written in the database: they are followed from memory until it works again", "err", err)
	case err == nil && k.failing:
		k.failing = false
		k.log.Info("the Alerts are written in the database again")
	}
}

func severity(level string) int {
	switch level {
	case store.AlertCritical:
		return 2
	case store.AlertWarning:
		return 1
	}
	return 0
}

func higher(a, b string) string {
	if severity(b) > severity(a) {
		return b
	}
	return a
}

func lower(a, b string) string {
	if severity(b) < severity(a) {
		return b
	}
	return a
}
