package measurements

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// figure is one thing measured about a subject: a column of every tier. A new
// one is added here and to figures, then given to record and read by series.
type figure string

const (
	cpu         figure = "cpu"          // percent of all the processors
	memory      figure = "memory"       // bytes used
	memoryTotal figure = "memory_total" // bytes
	netIn       figure = "net_in"       // bytes per second
	netOut      figure = "net_out"
	diskUsed    figure = "disk_used" // bytes
	diskTotal   figure = "disk_total"
)

var figures = []figure{cpu, memory, memoryTotal, netIn, netOut, diskUsed, diskTotal}

// tier is a table holding the history of every subject at one resolution.
type tier struct {
	table string
	width int64 // seconds a row covers, from its time on
	kept  int64 // seconds before a row is deleted
}

const day = 24 * 60 * 60

var (
	samples  = tier{"samples", int64(step / time.Second), day}
	minutes  = tier{"minutes", 60, 7 * day}
	quarters = tier{"quarters", 15 * 60, 90 * day}

	// averages are worked out from the samples, never from one another.
	averages = []tier{minutes, quarters}
)

// Period is how far back a series goes.
type Period string

// span is what a Period is drawn from: so many points, each the average of the
// rows of a tier over so many seconds.
type span struct {
	tier   tier
	step   int64
	points int64
}

var spans = map[Period]span{
	"1h":  {samples, 10, 360},
	"24h": {samples, 5 * 60, 288},
	"7d":  {minutes, 30 * 60, 336},
	"90d": {quarters, 6 * 60 * 60, 360},
}

// ParsePeriod reads the name of a Period.
func ParsePeriod(s string) (Period, error) {
	if _, ok := spans[Period(s)]; !ok {
		return "", errors.New("must be 1h, 24h, 7d or 90d")
	}
	return Period(s), nil
}

// schema makes an empty file. Its text is also the file's format (file.go): a
// change to it sets the files of before aside, so it needs no migration.
var schema = func() string {
	var b strings.Builder
	// Whose history it is. A subject that is not here has no averages, and its
	// samples are never deleted.
	b.WriteString("CREATE TABLE subjects (id INTEGER PRIMARY KEY, kind TEXT NOT NULL, project TEXT NOT NULL, name TEXT NOT NULL,\n" +
		"  memory_limit REAL,\n" + // the last one known of a service or a container
		"  UNIQUE (kind, project, name));\n")
	fmt.Fprintf(&b, "INSERT INTO subjects (id, kind, project, name) VALUES (%d, '%s', '', ''), (%d, '%s', '', 'Data');\n", theServer, kindServer, dataDisk, kindDisk)
	// Up to when the averages of a tier are worked out.
	b.WriteString("CREATE TABLE averaged (tier TEXT PRIMARY KEY, until INTEGER NOT NULL) WITHOUT ROWID;\n")
	for _, t := range append([]tier{samples}, averages...) {
		fmt.Fprintf(&b, "CREATE TABLE %s (subject INTEGER NOT NULL, time INTEGER NOT NULL", t.table)
		for _, f := range figures {
			fmt.Fprintf(&b, ", %s REAL", f)
			if t != samples {
				fmt.Fprintf(&b, ", %s_n INTEGER NOT NULL", f) // how many samples it is the average of
			}
		}
		b.WriteString(", PRIMARY KEY (subject, time)) WITHOUT ROWID;\n")
	}
	for _, t := range averages {
		fmt.Fprintf(&b, "INSERT INTO averaged (tier, until) VALUES ('%s', 0);\n", t.table)
	}
	return b.String()
}()

// subjectID is the id of a subject in the round under way, which adds it if it is
// new. Its memory limit is kept with it: only the last one matters.
func subjectID(ctx context.Context, tx *sql.Tx, s subject, u used) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO subjects (kind, project, name, memory_limit) VALUES (:kind, :project, :name, :limit)
		ON CONFLICT DO UPDATE SET memory_limit = iif(:known, excluded.memory_limit, memory_limit) RETURNING id`,
		sql.Named("kind", s.kind), sql.Named("project", s.project), sql.Named("name", s.name),
		sql.Named("limit", u.limit), sql.Named("known", u.memory != nil)).Scan(&id)
	return id, err
}

// noSubject is the id of none.
const noSubject = -1

// findSubject is the id of a subject and its memory limit, noSubject when it has
// no history.
func findSubject(ctx context.Context, db *sql.DB, s subject) (id int64, limit *float64, err error) {
	err = db.QueryRowContext(ctx, `SELECT id, memory_limit FROM subjects WHERE kind = ? AND project = ? AND name = ?`, s.kind, s.project, s.name).Scan(&id, &limit)
	if errors.Is(err, sql.ErrNoRows) {
		return noSubject, nil, nil
	}
	return id, limit, err
}

// columns writes a list of columns, from what each figure gives.
func columns(format string) string {
	var b strings.Builder
	for _, f := range figures {
		b.WriteString(", " + strings.ReplaceAll(format, "?", string(f)))
	}
	return b.String()
}

// record keeps what was measured about a subject; nil is what is not known. A
// second round of the same slot, after a restart, only completes the first.
func record(ctx context.Context, tx *sql.Tx, subject, slot int64, measured map[figure]*float64) error {
	args := []any{sql.Named("subject", subject), sql.Named("slot", slot)}
	var names, values, set []string
	for _, f := range figures {
		if v := measured[f]; v != nil {
			args = append(args, sql.Named(string(f), *v))
			names, values = append(names, string(f)), append(values, ":"+string(f))
			set = append(set, fmt.Sprintf("%s = excluded.%s", f, f))
		}
	}
	if len(names) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, fmt.Sprintf( //nolint:gosec // names from the constants above
		`INSERT INTO samples (subject, time, %s) VALUES (:subject, :slot, %s) ON CONFLICT DO UPDATE SET %s`,
		strings.Join(names, ", "), strings.Join(values, ", "), strings.Join(set, ", ")), args...)
	return err
}

// tidy works out the averages whose time is over at slot, those missed while
// Marineris was stopped included, then deletes what is too old.
func tidy(ctx context.Context, tx *sql.Tx, slot int64) error {
	moved := false
	for _, t := range averages {
		end := slot - slot%t.width
		var until int64
		if err := tx.QueryRowContext(ctx, `SELECT until FROM averaged WHERE tier = ?`, t.table).Scan(&until); err != nil {
			return err
		}
		if until == end {
			continue
		}
		moved = true
		// Later than end when the clock was set back: these averages are worked
		// out again as their time comes.
		if until < end {
			if _, err := tx.ExecContext(ctx, fmt.Sprintf( //nolint:gosec // names from the constants above
				`INSERT OR REPLACE INTO %s (subject, time%s)
				SELECT subject, time - time %% %d%s FROM samples
				WHERE subject IN (SELECT id FROM subjects) AND time >= ? AND time < ? GROUP BY 1, 2`,
				t.table, columns("?, ?_n"), t.width, columns("avg(?), count(?)")), until, end); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE averaged SET until = ? WHERE tier = ?`, end, t.table); err != nil {
			return err
		}
	}
	if !moved {
		return nil
	}
	for _, t := range append([]tier{samples}, averages...) {
		// Whole quarters: an average worked out again finds all its samples.
		before := slot - t.kept
		before -= before % quarters.width
		if _, err := tx.ExecContext(ctx, fmt.Sprintf( //nolint:gosec // names from the constants above
			`DELETE FROM %s WHERE subject IN (SELECT id FROM subjects) AND time < ?`, t.table), before); err != nil {
			return err
		}
	}
	// Those that have nothing left. The quarters under way are in the samples.
	_, err := tx.ExecContext(ctx, `DELETE FROM subjects WHERE kind IN (?, ?)
		AND NOT EXISTS (SELECT 1 FROM samples WHERE subject = id)
		AND NOT EXISTS (SELECT 1 FROM minutes WHERE subject = id)
		AND NOT EXISTS (SELECT 1 FROM quarters WHERE subject = id)`, kindService, kindContainer)
	return err
}

// rows is the query of the rows of a tier for :subject between :start and :end,
// each with the number of samples behind each figure. What is not averaged yet
// comes from the samples: a value does not depend on when it is asked for.
func (t tier) rows() string {
	if t == samples {
		return `SELECT time` + columns("?, ? IS NOT NULL AS ?_n") + ` FROM samples
			WHERE subject = :subject AND time BETWEEN :start AND :end`
	}
	until := fmt.Sprintf(`(SELECT until FROM averaged WHERE tier = '%s')`, t.table)
	return fmt.Sprintf(`SELECT time%s FROM %s
			WHERE subject = :subject AND time BETWEEN :start AND :end AND time < %s
		UNION ALL SELECT time - time %% %d%s FROM samples
			WHERE subject = :subject AND time BETWEEN :start AND :end AND time >= %s GROUP BY 1`,
		columns("?, ?_n"), t.table, until, t.width, columns("avg(?), count(?)"), until)
}

// series reads the history of a subject over a Period, up to the round of slot
// end. Every figure has its series, empty when nothing is known.
func series(ctx context.Context, db *sql.DB, subject int64, p Period, end int64) (map[figure]*Series, error) {
	s := spans[p]
	last := end - end%s.step
	start := last - (s.points-1)*s.step
	out := map[figure]*Series{}
	for _, f := range figures {
		out[f] = &Series{Start: time.Unix(start, 0).UTC(), Step: int(s.step), Values: make([]*float64, s.points)}
	}
	period := []any{sql.Named("subject", subject), sql.Named("start", start), sql.Named("end", end)}

	rows, err := db.QueryContext(ctx, fmt.Sprintf( //nolint:gosec // names from the constants above
		`SELECT (time - :start) / %d%s FROM (%s) GROUP BY 1`,
		s.step, columns("sum(? * ?_n), sum(?_n), max(?)"), s.tier.rows()), period...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type point struct {
		sum     *float64
		n       int64
		highest *float64
	}
	points := make([]point, len(figures))
	totals := make([]point, len(figures))
	var i int64
	into := []any{&i}
	for f := range points {
		into = append(into, &points[f].sum, &points[f].n, &points[f].highest)
	}
	for rows.Next() {
		if err := rows.Scan(into...); err != nil {
			return nil, err
		}
		for f, name := range figures {
			p, total := points[f], &totals[f]
			if p.n == 0 {
				continue
			}
			value := *p.sum / float64(p.n)
			out[name].Values[i] = &value
			if total.n == 0 {
				total.sum, total.highest = new(float64), p.highest
			}
			*total.sum += *p.sum
			total.n += p.n
			if *p.highest > *total.highest {
				total.highest = p.highest
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for f, name := range figures {
		if total := totals[f]; total.n > 0 {
			average := *total.sum / float64(total.n)
			out[name].Average, out[name].Highest = &average, total.highest
		}
	}

	current := []any{}
	for _, f := range figures {
		current = append(current, &out[f].Current)
	}
	err = db.QueryRowContext(ctx, `SELECT `+strings.TrimPrefix(columns("?"), ", ")+` FROM samples WHERE subject = ? AND time = ?`, subject, end).Scan(current...) //nolint:gosec // names from the constants above
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return out, nil
}

// lastKnown is the last value of a figure over a Period, nil when there is none.
func lastKnown(ctx context.Context, db *sql.DB, subject int64, f figure, p Period, end int64) (*float64, error) {
	s := spans[p]
	var v float64
	err := db.QueryRowContext(ctx, fmt.Sprintf( //nolint:gosec // names from the constants above
		`SELECT %s FROM (%s) WHERE %s IS NOT NULL ORDER BY time DESC LIMIT 1`, f, s.tier.rows(), f),
		sql.Named("subject", subject), sql.Named("start", end-end%s.step-(s.points-1)*s.step), sql.Named("end", end)).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &v, err
}
