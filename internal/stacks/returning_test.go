package stacks

import (
	"context"
	"errors"
	"testing"
)

// What ran a moment ago comes back from the same file, whatever became of the
// policy meanwhile; anything else is judged.
func TestAReturnIsNotJudgedByThePolicy(t *testing.T) {
	d := Definition{Name: "s", Compose: []byte("services:\n  app: {image: 'app:1', privileged: true}\n")}
	for name, do := range map[string]func(*Manager, Definition) error{
		"running": func(m *Manager, d Definition) error {
			return m.ReplaceContainers(context.Background(), d, []string{"app"})
		},
		"stopped": func(m *Manager, d Definition) error {
			return m.ReplaceStoppedContainers(context.Background(), d, []string{"app"})
		},
	} {
		e, m := startAppAndDatabase(t)
		var refused *PolicyError
		if err := do(m, d); !errors.As(err, &refused) || len(e.changes) != 0 {
			t.Errorf("%s, an Update: %v, changes %q", name, err, e.changes)
		}
		back := d
		back.Returning = true
		if err := do(m, back); err != nil || len(e.created) != 1 {
			t.Errorf("%s, a return: %v, %d containers created", name, err, len(e.created))
		}
		back.Compose = []byte("{")
		if err := do(m, back); err == nil {
			t.Errorf("%s: a file that cannot be read is deployed", name)
		}
	}
}
