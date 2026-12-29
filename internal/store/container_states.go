package store

import (
	"context"
	"database/sql"
	"time"
)

// How a container was last seen.
const (
	ContainerRunning = "running"
	ContainerStopped = "stopped" // it ended on request
	ContainerEnded   = "ended"
)

// ContainerState is what was last seen of a container that ran.
type ContainerState struct {
	State string
	// How it ended, unless it runs. Unseen: nobody saw it end.
	ExitCode            int
	OutOfMemory, Unseen bool
	EndedAt             time.Time
}

// ContainerStates returns what was last seen of the containers, by ID.
func (s *Store) ContainerStates(ctx context.Context) (map[string]ContainerState, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT container, state, exit_code, out_of_memory, unseen, ended_at FROM container_states`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ContainerState{}
	for rows.Next() {
		var id string
		var c ContainerState
		var ended sql.NullTime
		if err := rows.Scan(&id, &c.State, &c.ExitCode, &c.OutOfMemory, &c.Unseen, &ended); err != nil {
			return nil, err
		}
		if ended.Valid {
			c.EndedAt = ended.Time.UTC()
		}
		out[id] = c
	}
	return out, rows.Err()
}

// SaveContainerStates writes what changed, by ID, and forgets the containers that
// are gone: all of it or nothing.
func (s *Store) SaveContainerStates(ctx context.Context, changed map[string]ContainerState, gone []string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for id, c := range changed {
			ended := sql.NullTime{Time: c.EndedAt, Valid: !c.EndedAt.IsZero()}
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO container_states(container, state, exit_code, out_of_memory, unseen, ended_at) VALUES (?, ?, ?, ?, ?, ?)`,
				id, c.State, c.ExitCode, c.OutOfMemory, c.Unseen, ended); err != nil {
				return err
			}
		}
		for _, id := range gone {
			if _, err := tx.ExecContext(ctx, `DELETE FROM container_states WHERE container = ?`, id); err != nil {
				return err
			}
		}
		return nil
	})
}
