package stacks

import (
	"errors"
	"testing"
)

func TestCheckName(t *testing.T) {
	t.Parallel()
	silent := fakeDocker{err: errors.New("connection refused")}
	m := NewManager(t.TempDir(), "tcp://127.0.0.1:1", nil, nil, installation(t, "homelab", "marineris-apps"), "marineris-apps")
	check := func(name string, want error) {
		t.Helper()
		if err := m.CheckName(t.Context(), name); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
	check("marineris", ErrOwnProject)
	check("homelab", ErrOwnProject)
	check("marineris-tools", nil)
	check("media", nil)

	// The name does not change while Marineris runs: once seen, it is known.
	m.docker = silent
	check("homelab", ErrOwnProject)
	check("media", nil)

	m = NewManager(t.TempDir(), "tcp://127.0.0.1:1", nil, nil, silent, "marineris-apps")
	check("marineris", ErrOwnProject)
	check("media", ErrOwnProjectUnknown)
}

// The manager itself never hands such a name to Compose.
func TestTheManagerRefusesToActOnMarinerisProject(t *testing.T) {
	t.Parallel()
	m := NewManager(t.TempDir(), "tcp://127.0.0.1:1", nil, nil, installation(t, "homelab", "marineris-apps"), "marineris-apps")
	compose := []byte("services: {app: {image: x}}\n")
	for _, name := range []string{"marineris", "homelab"} {
		_, down := m.Down(t.Context(), name, true)
		for action, err := range map[string]error{
			"deploy":   m.Deploy(t.Context(), name, compose, nil, nil),
			"recreate": m.Recreate(t.Context(), name, compose, nil, nil, nil, true),
			"down":     down,
		} {
			if !errors.Is(err, ErrOwnProject) {
				t.Errorf("%s %s: %v", action, name, err)
			}
		}
	}
}
