package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// Update is the Update of services of a stack, while it runs (Step) then once
// it is over (Outcome). A stack has one: the next one replaces it.
type Update struct {
	Stack string `json:"-"`
	// Actor is who asked for it.
	Actor string `json:"actor"`
	// Step is where it is, "" once it is over; Outcome is how it ended, ""
	// until then. Package updates names them.
	Step    string `json:"step,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	// Services are in the order of their dependencies.
	Services []UpdateService `json:"services"`
	// Failure is why it did not succeed; ReturnFailure, why the Previous images
	// did not start either.
	Failure       *UpdateFailure `json:"failure,omitempty"`
	ReturnFailure *UpdateFailure `json:"return_failure,omitempty"`
	// StillFailing are the services that did not work before it and still do
	// not, which is no failure of the Update.
	StillFailing []UpdateFailure `json:"still_failing,omitempty"`
	StartedAt    time.Time       `json:"started_at"`
	EndedAt      *time.Time      `json:"ended_at,omitempty"`
}

// UpdateService is a service of an Update as it was before it.
type UpdateService struct {
	Name string `json:"name"`
	// Image is the name of its image, in the compose file.
	Image string `json:"image"`
	// Ran is the ID of the image its container ran: the one to return to.
	Ran string `json:"ran"`
	// Tagged is the ID of the image the name pointed to on this server, ""
	// without one. Another stack may have moved it away from Ran.
	Tagged string `json:"tagged"`
	// State is that of its containers (package updates).
	State string `json:"state"`
	// Task: it is a one-shot task, which has to end.
	Task bool `json:"task,omitempty"`
	// New is the ID of the image to give it, "" when it already runs the one its
	// name leads to. Known once everything is downloaded.
	New string `json:"new,omitempty"`
	// Follows: it keeps its image, and was not asked for. Its containers are
	// replaced because they share a namespace of others that are.
	Follows bool `json:"follows,omitempty"`
	// Replaced: its containers have been, or are being, replaced.
	Replaced bool `json:"replaced"`
	// Made: its new containers are made, on the images the step asks for. Unlike
	// Replaced, it is recorded once done, and a return starts without it.
	Made bool `json:"made,omitempty"`
	// Apps are the names of its containers that were on the apps network.
	Apps []string `json:"apps,omitempty"`
}

// UpdateFailure is why an Update, or its return, failed. Service is "" when it
// is not about one of them.
type UpdateFailure struct {
	Service string `json:"service,omitempty"`
	Reason  string `json:"reason"`
}

// PreviousImage is the image a service ran before its last Update.
type PreviousImage struct {
	// Name is the name the image was used under; ID identifies it.
	Name, ID string
	At       time.Time
}

// BeginUpdate records an Update before it changes anything. It fails with
// ErrUpdateRunning when the stack has one that is not over.
func (s *Store) BeginUpdate(ctx context.Context, u *Update) error {
	u.StartedAt = s.now()
	record, err := json.Marshal(u)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO stack_updates(stack, running, record) VALUES (?, 1, ?)
		ON CONFLICT (stack) DO UPDATE SET running = 1, record = excluded.record WHERE running = 0`, u.Stack, string(record))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return ErrUpdateRunning
}

// SaveUpdate records where a running Update is.
func (s *Store) SaveUpdate(ctx context.Context, u *Update) error {
	record, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return s.execOne(ctx, `UPDATE stack_updates SET record = ? WHERE stack = ? AND running = 1`, string(record), u.Stack)
}

// EndUpdate records the result of an Update and, by service, the Previous
// images it leaves.
func (s *Store) EndUpdate(ctx context.Context, u *Update, previous map[string]PreviousImage) error {
	now := s.now()
	u.EndedAt = &now
	record, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE stack_updates SET running = 0, record = ? WHERE stack = ?`, string(record), u.Stack); err != nil {
			return err
		}
		for service, p := range previous {
			if _, err := tx.ExecContext(ctx, `INSERT INTO stack_service_images(stack, service, previous_name, previous_image, previous_at) VALUES (?, ?, ?, ?, ?)
				ON CONFLICT (stack, service) DO UPDATE SET previous_name = excluded.previous_name, previous_image = excluded.previous_image, previous_at = excluded.previous_at`,
				u.Stack, service, p.Name, p.ID, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// GetUpdate returns the Update of a stack that runs, or the last one
// (ErrNotFound when it never had one).
func (s *Store) GetUpdate(ctx context.Context, stack string) (*Update, error) {
	var record string
	if err := s.db.QueryRowContext(ctx, `SELECT record FROM stack_updates WHERE stack = ?`, stack).Scan(&record); err != nil {
		return nil, notFound(err)
	}
	u := &Update{Stack: stack}
	return u, json.Unmarshal([]byte(record), u)
}

// RunningUpdates returns the stacks whose Update is not over.
func (s *Store) RunningUpdates(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT stack FROM stack_updates WHERE running = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var stack string
		if err := rows.Scan(&stack); err != nil {
			return nil, err
		}
		out[stack] = true
	}
	return out, rows.Err()
}

// UnfinishedUpdates returns the Updates that are not over, in the order they
// were asked for.
func (s *Store) UnfinishedUpdates(ctx context.Context) ([]*Update, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT stack, record FROM stack_updates WHERE running = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Update
	for rows.Next() {
		var record string
		u := &Update{}
		if err := rows.Scan(&u.Stack, &record); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(record), u); err != nil {
			return nil, fmt.Errorf("the update of %s: %w", u.Stack, err)
		}
		out = append(out, u)
	}
	slices.SortStableFunc(out, func(a, b *Update) int { return a.StartedAt.Compare(b.StartedAt) })
	return out, rows.Err()
}

// PreviousImages returns the Previous image of the services of a stack that
// have one.
func (s *Store) PreviousImages(ctx context.Context, stack string) (map[string]PreviousImage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT service, previous_name, previous_image, previous_at FROM stack_service_images WHERE stack = ? AND previous_image <> ''`, stack)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]PreviousImage{}
	for rows.Next() {
		var service string
		var p PreviousImage
		var at sql.NullTime
		if err := rows.Scan(&service, &p.Name, &p.ID, &at); err != nil {
			return nil, err
		}
		p.At = at.Time.UTC()
		out[service] = p
	}
	return out, rows.Err()
}
