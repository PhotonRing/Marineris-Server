package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// Update is the Update of services of a stack, or the return of one by hand,
// while it runs (Step) then once it is over (Outcome). A stack has one: the next
// one replaces it.
type Update struct {
	Stack string `json:"-"`
	// Return: it returns a service to its Previous image, by hand. It is recorded
	// as an Update that is being returned: Ran is that Previous image, New the
	// image to leave. There is nothing to go back to when it fails, which
	// ReturnFailure tells.
	Return bool `json:"return,omitempty"`
	// Actor is who asked for it.
	Actor string `json:"actor"`
	// Automatic: Marineris makes it by itself, after its daily check.
	Automatic bool `json:"automatic,omitempty"`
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
	// Stayed: it could not be returned, and still runs New.
	Stayed bool `json:"stayed,omitempty"`
	// Apps are the names of its containers that were on the apps network.
	Apps []string `json:"apps,omitempty"`
}

// UpdateFailure is why an Update, or its return, failed. Service is "" when it
// is not about one of them.
type UpdateFailure struct {
	Service string `json:"service,omitempty"`
	Reason  string `json:"reason"`
}

// ServiceImages is what is remembered of the images of a service.
type ServiceImages struct {
	Previous *PreviousImage
	Left     *LeftImage
}

// Why an image was left.
const (
	LeftByFailure = "update_failed" // the last Update failed
	LeftByHand    = "returned"      // someone returned from it
)

// LeftImage is the newer images a service returned from, until an Update
// succeeds: no Automatic update installs them again.
type LeftImage struct {
	// Name is the name the images were used under.
	Name string
	// Digests are those that may identify them in their registry.
	Digests []string
	// Why is LeftByFailure as soon as an Update to one of them failed, otherwise
	// LeftByHand.
	Why string
}

// PreviousImage is the image a service ran before its last Update.
type PreviousImage struct {
	// Name is the name the image was used under; ID identifies it.
	Name, ID string
	// At is when it was replaced.
	At time.Time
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

// EndUpdate records the result of an Update and, for the services given, what is
// now remembered of their images. A Previous image without a time was replaced
// now. An Automatic update that failed is also kept apart (AutomaticFailures),
// until an Update succeeds and leaves no service on an older image because of a
// failure.
func (s *Store) EndUpdate(ctx context.Context, u *Update, images map[string]ServiceImages) error {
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
		for service, i := range images {
			var p PreviousImage
			var at *time.Time
			if i.Previous != nil {
				p = *i.Previous
				if at = &p.At; at.IsZero() {
					at = &now
				}
			}
			var l LeftImage
			if i.Left != nil {
				l = *i.Left
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO stack_service_images(stack, service, previous_name, previous_image, previous_at, left_name, left_digests, left_why)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, u.Stack, service, p.Name, p.ID, at, l.Name, strings.Join(l.Digests, " "), l.Why); err != nil {
				return err
			}
		}
		switch failed := u.Failure != nil || u.ReturnFailure != nil; {
		case failed && u.Automatic:
			_, err = tx.ExecContext(ctx, `UPDATE stack_updates SET failure = record WHERE stack = ?`, u.Stack)
		case !failed && !u.Return && slices.ContainsFunc(u.Services, func(s UpdateService) bool { return s.New != "" }):
			_, err = tx.ExecContext(ctx, `UPDATE stack_updates SET failure = '' WHERE stack = ?1
				AND NOT EXISTS (SELECT 1 FROM stack_service_images WHERE stack = ?1 AND left_why = ?2)`, u.Stack, LeftByFailure)
		}
		return err
	})
}

// AutomaticFailures returns the last Automatic update of each stack that failed,
// by name of the stack, until it is closed or an Update succeeds (EndUpdate).
func (s *Store) AutomaticFailures(ctx context.Context) ([]*Update, error) {
	return s.updates(ctx, `SELECT stack, failure FROM stack_updates WHERE failure <> '' ORDER BY stack`)
}

// CloseAutomaticFailure closes the one of a stack that began at this time, and
// tells whether it was still there.
func (s *Store) CloseAutomaticFailure(ctx context.Context, stack string, startedAt time.Time) (closed bool, err error) {
	var record string
	if err := s.db.QueryRowContext(ctx, `SELECT failure FROM stack_updates WHERE stack = ? AND failure <> ''`, stack).Scan(&record); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	var u Update
	if err := json.Unmarshal([]byte(record), &u); err != nil || !u.StartedAt.Equal(startedAt) {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE stack_updates SET failure = '' WHERE stack = ? AND failure = ?`, stack, record)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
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
	out, err := s.updates(ctx, `SELECT stack, record FROM stack_updates WHERE running = 1`)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b *Update) int { return a.StartedAt.Compare(b.StartedAt) })
	return out, nil
}

// updates reads the names of stacks and records of Updates that a query selects.
func (s *Store) updates(ctx context.Context, query string) ([]*Update, error) {
	rows, err := s.db.QueryContext(ctx, query)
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
	return out, rows.Err()
}

// ServiceImages returns what is remembered of the images of the services of a
// stack.
func (s *Store) ServiceImages(ctx context.Context, stack string) (map[string]ServiceImages, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT service, previous_name, previous_image, previous_at, left_name, left_digests, left_why
		FROM stack_service_images WHERE stack = ?`, stack)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ServiceImages{}
	for rows.Next() {
		var service, digests string
		var p PreviousImage
		var l LeftImage
		var at sql.NullTime
		if err := rows.Scan(&service, &p.Name, &p.ID, &at, &l.Name, &digests, &l.Why); err != nil {
			return nil, err
		}
		var i ServiceImages
		if p.ID != "" {
			p.At = at.Time.UTC()
			i.Previous = &p
		}
		if l.Why != "" {
			l.Digests = strings.Fields(digests)
			i.Left = &l
		}
		out[service] = i
	}
	return out, rows.Err()
}

// PreviousImages returns the Previous image of the services of a stack that
// have one.
func (s *Store) PreviousImages(ctx context.Context, stack string) (map[string]PreviousImage, error) {
	images, err := s.ServiceImages(ctx, stack)
	if err != nil {
		return nil, err
	}
	out := map[string]PreviousImage{}
	for service, i := range images {
		if i.Previous != nil {
			out[service] = *i.Previous
		}
	}
	return out, nil
}

// NeededImages returns the IDs of the images that an Update or a return may
// still need: the Previous image of every service, and those that the operations
// that are not over started from or go to.
func (s *Store) NeededImages(ctx context.Context) (map[string]bool, error) {
	unfinished, err := s.UnfinishedUpdates(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, u := range unfinished {
		for _, i := range u.Services {
			out[i.Ran], out[i.Tagged], out[i.New] = true, true, true
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT previous_image FROM stack_service_images`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// ForgetImages forgets what is remembered of images that the services of a stack
// no longer name: applied are the names they were just deployed with, by
// service. With all, these are all the services the stack has. It returns the
// IDs of the Previous images it forgot.
func (s *Store) ForgetImages(ctx context.Context, stack string, applied map[string]string, all bool) (forgotten []string, err error) {
	before, err := s.PreviousImages(ctx, stack)
	if err != nil {
		return nil, err
	}
	for service, p := range before {
		if name, has := applied[service]; has && name != p.Name || !has && all {
			forgotten = append(forgotten, p.ID)
		}
	}
	return forgotten, s.tx(ctx, func(tx *sql.Tx) error {
		for service, name := range applied {
			if _, err := tx.ExecContext(ctx, `UPDATE stack_service_images SET previous_name = '', previous_image = '', previous_at = NULL
				WHERE stack = ? AND service = ? AND previous_name <> ?`, stack, service, name); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE stack_service_images SET left_name = '', left_digests = '', left_why = ''
				WHERE stack = ? AND service = ? AND left_name <> ?`, stack, service, name); err != nil {
				return err
			}
		}
		if !all {
			return nil
		}
		services, err := json.Marshal(append([]string{}, slices.Collect(maps.Keys(applied))...)) // [], never null
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM stack_service_images WHERE stack = ? AND service NOT IN (SELECT value FROM json_each(?))`, stack, string(services))
		return err
	})
}
