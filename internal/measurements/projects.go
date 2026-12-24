package measurements

import (
	"context"
	"database/sql"
	"fmt"
)

// RenameProject gives the history of a Compose project to its new name, in place
// of the one that name may have. A round under way keeps nothing of either.
func (h *History) RenameProject(ctx context.Context, from, to string) error {
	return h.move(ctx, from, to, func(tx *sql.Tx) error {
		if err := deleteProject(ctx, tx, to); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE subjects SET project = ? WHERE kind = ? AND project = ?`, to, kindService, from)
		return err
	})
}

// DeleteProject deletes the history of a Compose project. A round under way
// keeps nothing of it.
func (h *History) DeleteProject(ctx context.Context, project string) error {
	return h.move(ctx, project, "", func(tx *sql.Tx) error { return deleteProject(ctx, tx, project) })
}

// move forgets what is known of a project, or gives it to another name, then
// changes the file with f.
func (h *History) move(ctx context.Context, from, to string, f func(*sql.Tx) error) error {
	// Even if the file fails now: it may work again when the round is written.
	h.mu.Lock()
	h.moved[from] = true
	if to != "" {
		h.moved[to] = true
	}
	h.moveNetworks(from, to)
	h.mu.Unlock()
	return h.use(ctx, func(db *sql.DB) error { return transaction(ctx, db, f) })
}

// deleteProject also deletes the rows of its services: the id of a subject that
// is gone may be given again.
func deleteProject(ctx context.Context, tx *sql.Tx, project string) error {
	for _, t := range append([]tier{samples}, averages...) {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf( //nolint:gosec // names from the constants above
			`DELETE FROM %s WHERE subject IN (SELECT id FROM subjects WHERE kind = ? AND project = ?)`, t.table), kindService, project); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM subjects WHERE kind = ? AND project = ?`, kindService, project)
	return err
}
