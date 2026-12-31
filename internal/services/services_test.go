package services

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/photonring/marineris-server/internal/alerts"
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

// silent is a Docker that answers nothing about some containers until the question is
// given up.
type silent struct {
	Docker
	about map[string]bool
}

func (d silent) Inspect(ctx context.Context, ref string) (*docker.Detail, error) {
	if d.about[ref] {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &docker.Detail{Container: docker.Container{ID: ref, State: "exited"}, ExitCode: 3}, nil
}

// While Docker mounts the volumes of many containers, it answers nothing about them:
// the others are judged all the same, and the round ends in time.
func TestContainersThatDockerHoldsHoldNoOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := silent{about: map[string]bool{}}
		var list []docker.Container
		for i := range 50 {
			id := fmt.Sprintf("held-%02d", i)
			d.about[id] = true
			list = append(list, docker.Container{ID: id, Name: id, State: "created"})
		}
		last := docker.Container{ID: "last", Name: "last", State: "running"}
		tr := New(slog.New(slog.DiscardHandler), d, nowhere{}, 2*time.Minute)
		all := func(string) bool { return true }
		at := time.Now()
		if _, err := tr.Round(t.Context(), at, append(list, last), nil, all); err != nil {
			t.Fatal(err)
		}
		last.State = "exited" // and nobody saw it end
		var found []alerts.Finding
		for range 14 {
			at = at.Add(10 * time.Second)
			began := time.Now()
			var err error
			if found, err = tr.Round(t.Context(), at, append(list, last), nil, all); err != nil {
				t.Fatal(err)
			}
			if took := time.Since(began); took > asking {
				t.Fatalf("a round took %s", took)
			}
		}
		n := slices.IndexFunc(found, func(f alerts.Finding) bool { return f.Subject == "last" })
		if n < 0 || found[n].Type != Stopped || found[n].Figures.ExitCode != 3 {
			t.Errorf("found %+v", found)
		}
	})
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
		tr := New(slog.New(slog.DiscardHandler), silent{}, nowhere{}, 2*time.Minute)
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
