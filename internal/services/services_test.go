package services

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

// nowhere keeps nothing.
type nowhere struct{}

func (nowhere) ContainerStates(context.Context) (map[string]store.ContainerState, error) {
	return nil, nil
}
func (nowhere) SaveContainerStates(context.Context, map[string]store.ContainerState, []string) error {
	return nil
}

// A service whose worst problem is of a type that is off shows the next one.
func TestATypeThatIsOffLeavesRoomForTheOthers(t *testing.T) {
	const both = "both"
	for _, c := range []struct {
		off  []string
		want string
	}{
		{nil, Stopped},
		{[]string{Stopped}, Unhealthy},
		{[]string{Unhealthy}, Stopped},
		{[]string{Stopped, Unhealthy}, ""},
	} {
		tr := New(slog.New(slog.DiscardHandler), nil, nowhere{}, 2*time.Minute)
		watches := func(alertType string) bool { return !slices.Contains(c.off, alertType) }
		at := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
		one := docker.Container{ID: "1", Name: "one", Stack: both, Service: both, State: "running"}
		two := docker.Container{ID: "2", Name: "two", Stack: both, Service: both, State: "running", Health: "unhealthy"}
		round := func() string {
			t.Helper()
			found, err := tr.Round(t.Context(), at, []docker.Container{one, two}, nil, watches)
			if err != nil || len(found) != 1 {
				t.Fatalf("%v %v", found, err)
			}
			at = at.Add(3 * time.Minute)
			return found[0].Type
		}
		round()
		tr.happened(docker.Event{ID: "1", Action: docker.EventDie, At: at.Add(-time.Minute), ExitCode: 1})
		one.State = "exited"
		round()
		if got := round(); got != c.want {
			t.Errorf("without %q: %q, want %q", c.off, got, c.want)
		}
	}
}
