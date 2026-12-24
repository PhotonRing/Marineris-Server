package measurements

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// ServiceUse is what a service used over a Period, or a container that has none.
type ServiceUse struct {
	// Stack is the Compose project, whether or not it is a Stack; "" for a
	// container that Compose did not make.
	Stack string `json:"stack"`
	Name  string `json:"name"` // of the service, or of the container
	// Container is the name of one of its containers, "" when there is none.
	Container string `json:"container"`
	// Running, System, Container and the network's Elsewhere are as of the last
	// round where Docker answered.
	Running bool `json:"running"`
	System  bool `json:"system"` // part of Marineris
	// ServicePage is for the API to fill in: its service has a page.
	ServicePage bool       `json:"service_page"`
	CPU         Figures    `json:"cpu"`    // percent of all the server's processors
	Memory      Figures    `json:"memory"` // bytes
	Network     NetworkNow `json:"network"`
}

// Figures sum up a Series; they have the same values.
type Figures struct {
	Current *float64 `json:"current"`
	Average *float64 `json:"average"`
	Highest *float64 `json:"highest"`
}

// NetworkNow is what goes in and out at the last round, in bytes per second. When
// Elsewhere is set, it is counted there, or nowhere.
type NetworkNow struct {
	In        *float64   `json:"in"`
	Out       *float64   `json:"out"`
	Elsewhere *Elsewhere `json:"elsewhere"`
}

// Services gives what every service used, up to the last round, by Stack then
// name: those that have figures in the Period, and those that run.
func (h *History) Services(ctx context.Context, p Period) ([]ServiceUse, error) {
	end := h.end()
	var used map[subject]ServiceUse
	var known map[subject]seen
	err := h.use(ctx, func(db *sql.DB) (err error) {
		used, err = usedOver(ctx, db, p, end)
		if all := h.seen.Load(); all != nil {
			known = *all
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	for s, one := range known {
		if _, measured := used[s]; !measured && one.running {
			used[s] = ServiceUse{}
		}
	}
	out := make([]ServiceUse, 0, len(used))
	for s, u := range used {
		one := known[s]
		u.Stack, u.Name = s.project, s.name
		u.Container, u.Running, u.System, u.Network.Elsewhere = one.container, one.running, one.system, one.elsewhere
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b ServiceUse) int {
		if a.Stack != b.Stack {
			return strings.Compare(a.Stack, b.Stack)
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// usedOver sums up the same rows as series, for every service at once. Each half
// of them is summed up in the order of its table: sorting them together takes twice
// as long (70 ms for 31 services over 90 days this way).
func usedOver(ctx context.Context, db *sql.DB, p Period, end int64) (map[subject]ServiceUse, error) {
	const ofServices = `subject IN (SELECT id FROM subjects WHERE kind IN ('` + string(kindService) + `', '` + string(kindContainer) + `'))`
	s := spans[p]
	var halves []string
	for _, rows := range s.tier.halves(ofServices, cpu, memory) {
		halves = append(halves, `SELECT subject`+columns("sum(? * ?_n) AS ?_sum, sum(?_n) AS ?_n, max(?) AS ?", cpu, memory)+` FROM (`+rows+`) GROUP BY subject`)
	}
	rows, err := db.QueryContext(ctx, fmt.Sprintf( //nolint:gosec // names from the constants above
		`SELECT kind, project, name, used.*, now.cpu, now.memory, now.net_in, now.net_out
		FROM (SELECT subject AS id%s FROM (%s) GROUP BY subject) AS used
		JOIN subjects USING (id)
		LEFT JOIN samples AS now ON now.subject = id AND now.time = :end`,
		columns("sum(?_sum) / sum(?_n), max(?)", cpu, memory), strings.Join(halves, " UNION ALL ")),
		sql.Named("start", s.start(end)), sql.Named("end", end))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[subject]ServiceUse{}
	for rows.Next() {
		var of subject
		var u ServiceUse
		var id int64
		if err := rows.Scan(&of.kind, &of.project, &of.name, &id, &u.CPU.Average, &u.CPU.Highest, &u.Memory.Average, &u.Memory.Highest,
			&u.CPU.Current, &u.Memory.Current, &u.Network.In, &u.Network.Out); err != nil {
			return nil, err
		}
		out[of] = u
	}
	return out, rows.Err()
}
