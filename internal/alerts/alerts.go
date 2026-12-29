// Package alerts owns the Alerts: told what is wrong at a time, it opens them,
// changes their level and closes them. How the problems are found, and what is
// said of an Alert, is the business of others: it knows neither Docker nor HTTP.
package alerts

import (
	"cmp"
	"context"
	"crypto/rand"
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
}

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
		a.ClosedAt = &at
	default:
		a.Type, a.Level, a.Figures = f.Type, level, f.Figures
	}
	if a == before {
		return nil
	}
	k.unsaved[a.ID] = a
	if a.ClosedAt != nil {
		delete(k.open, s)
		return []Change{{Closed, a}}
	}
	k.open[s] = a
	switch {
	case !open:
		return []Change{{Opened, a}}
	case severity(a.Level) > severity(before.Level):
		return []Change{{Rose, a}}
	}
	return nil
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

// Count tells how many Alerts the bell shows, and how many of them are critical.
func (k *Keeper) Count(ctx context.Context) (count, critical int, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.load(ctx); err != nil {
		return 0, 0, err
	}
	for _, a := range k.open {
		count++
		if a.Level == store.AlertCritical {
			critical++
		}
	}
	return count, critical, nil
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
