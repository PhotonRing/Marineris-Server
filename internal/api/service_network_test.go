package api

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/measurements"
)

// carried gives what the network of a container has carried so far.
func (m *measured) carried(name string, in, out uint64) {
	m.t.Helper()
	m.uses(name, docker.Usage{CPU: 1, SystemCPU: uint64(m.at.Unix()), Memory: 100, HasNetwork: true, NetIn: in, NetOut: out}) //nolint:gosec // a time after 1970
}

// carries is a round, ten seconds after the one before, once it has carried this.
func (m *measured) carries(name string, in, out uint64) {
	m.t.Helper()
	m.carried(name, in, out)
	m.round(10 * time.Second)
}

func wantElsewhere(t *testing.T, what string, got *measurements.Elsewhere, want measurements.Elsewhere) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("%s: the network is %+v, want %+v", what, got, want)
	}
}

func TestTheNetworkOfAService(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	m.carries(jellyfin, 1000, 100)
	m.carries(jellyfin, 3000, 100)
	m.carries(jellyfin, 3500, 400)
	m.carries(jellyfin, 3400, 500) // one of its networks was taken off
	m.carries(jellyfin, 3500, 600)
	m.silent(jellyfin)
	m.round(10 * time.Second)
	m.carries(jellyfin, 3700, 1000) // over twenty seconds
	got := m.service("media", "jellyfin").Network
	wantPoints(t, "in", got.In, "-", "200.0", "50.0", "-", "10.0", "-", "10.0")
	wantPoints(t, "out", got.Out, "-", "0.0", "30.0", "-", "10.0", "-", "20.0")
	if got.Elsewhere != nil {
		t.Errorf("elsewhere: %+v", got.Elsewhere)
	}
}

// Docker gives a container in the namespace of another the counters of that one:
// its traffic would be counted twice.
func TestTheTrafficOfAnotherIsNotCountedTwice(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	mustDo(t, m.admin, "POST", "/api/stacks", map[string]any{"name": "shows", "compose": "services:\n  browser:\n    image: nginx\n"})
	m.runs(docker.Container{Name: "browser", Stack: "shows", Service: "browser", NetworkMode: "container:" + jellyfin})
	for _, in := range []uint64{1000, 3000} {
		m.carried("browser", in, in)
		m.carries(jellyfin, in, in)
	}
	wantPoints(t, "its own", m.service("media", "jellyfin").Network.In, "-", "200.0")
	got := m.service("shows", "browser").Network
	wantPoints(t, "in", got.In, "-", "-")
	wantPoints(t, "out", got.Out, "-", "-")
}

// The network's counters may already be above those of before the restart.
func TestARestartGivesNoNetworkPoint(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	for _, u := range []docker.Usage{
		{CPU: 50, NetIn: 10, NetOut: 10},
		{CPU: 60, NetIn: 20, NetOut: 20},
		{CPU: 5, NetIn: 90, NetOut: 90},
		{CPU: 6, NetIn: 190, NetOut: 290},
	} {
		u.SystemCPU, u.HasNetwork = uint64(m.at.Unix()), true //nolint:gosec // a time after 1970
		m.uses(jellyfin, u)
		m.round(10 * time.Second)
	}
	got := m.service("media", "jellyfin").Network
	wantPoints(t, "in", got.In, "-", "1.0", "-", "10.0")
	wantPoints(t, "out", got.Out, "-", "1.0", "-", "20.0")
}

func TestAServiceWithoutANetworkOfItsOwnSaysWhereToLook(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	mustDo(t, m.admin, "POST", "/api/stacks", map[string]any{"name": "shows", "compose": "services:\n  browser:\n    image: nginx\n"})
	for _, c := range []docker.Container{
		{Name: "tools-vpn-1", ID: "aaaabbbbcccc", Stack: "tools", Service: "app"},
		{Name: "elsewhere-vpn-1", Stack: "elsewhere", Service: "vpn"},
		{Name: "tools-old-1", Stack: "tools", Service: "old"}, // no longer in the file
		{Name: "alone"},
		{Name: "on-the-server", NetworkMode: "host"},
		{Name: "closed", NetworkMode: "none"},
		{Name: "follower", NetworkMode: "container:tools-vpn-1"},
	} {
		m.runs(c)
	}
	for _, c := range []struct {
		mode string
		want measurements.Elsewhere
	}{
		{"host", measurements.Elsewhere{Uses: "server"}},
		{"none", measurements.Elsewhere{Uses: "none"}},
		{"container:aaaabbbbcccc", measurements.Elsewhere{Uses: "container", Container: "tools-vpn-1", Stack: "tools", Service: "app"}},
		{"container:aaaabbbb", measurements.Elsewhere{Uses: "container", Container: "tools-vpn-1", Stack: "tools", Service: "app"}},
		{"container:tools-vpn-1", measurements.Elsewhere{Uses: "container", Container: "tools-vpn-1", Stack: "tools", Service: "app"}},
		// Only a service that has a page is named.
		{"container:elsewhere-vpn-1", measurements.Elsewhere{Uses: "container", Container: "elsewhere-vpn-1"}},
		{"container:tools-old-1", measurements.Elsewhere{Uses: "container", Container: "tools-old-1"}},
		{"container:alone", measurements.Elsewhere{Uses: "container", Container: "alone"}},
		// Through another one: the network is that of the last.
		{"container:follower", measurements.Elsewhere{Uses: "container", Container: "tools-vpn-1", Stack: "tools", Service: "app"}},
		{"container:on-the-server", measurements.Elsewhere{Uses: "server"}},
		{"container:closed", measurements.Elsewhere{Uses: "none"}},
		{"container:0123456789", measurements.Elsewhere{Uses: "container"}}, // gone
	} {
		m.runs(docker.Container{Name: "browser", Stack: "shows", Service: "browser", NetworkMode: c.mode})
		m.uses("browser", docker.Usage{CPU: 1, SystemCPU: 1, Memory: 100})
		m.round(10 * time.Second)
		got := m.service("shows", "browser")
		wantElsewhere(t, c.mode, got.Network.Elsewhere, c.want)
		if got.Network.In.Current != nil || got.Network.In.Average != nil || got.Network.Out.Average != nil {
			t.Errorf("%s: figures: %+v", c.mode, got.Network)
		}
	}
}

// It is known as of the last round, whatever happened to the container since.
func TestWhereToLookStaysKnown(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	server := measurements.Elsewhere{Uses: "server"}
	mustDo(t, m.admin, "POST", "/api/stacks", map[string]any{"name": "shows", "compose": "services:\n  browser:\n    image: nginx\n"})
	browser := docker.Container{Name: "browser", Stack: "shows", Service: "browser", NetworkMode: "host"}
	m.runs(browser)
	m.round(10 * time.Second)
	wantElsewhere(t, "without an answer about its use", m.service("shows", "browser").Network.Elsewhere, server)
	m.docker.listErr = errors.New("connection refused")
	m.round(10 * time.Second)
	m.docker.listErr = nil
	wantElsewhere(t, "while Docker does not answer", m.service("shows", "browser").Network.Elsewhere, server)
	browser.State = "exited"
	m.runs(browser)
	m.round(10 * time.Second)
	wantElsewhere(t, "once stopped", m.service("shows", "browser").Network.Elsewhere, server)

	// It gets a network of its own.
	m.runs(docker.Container{Name: "browser", ID: "another", Stack: "shows", Service: "browser", NetworkMode: "shows_default"})
	m.carries("browser", 10, 10)
	m.carries("browser", 20, 30)
	got := m.service("shows", "browser").Network
	if got.Elsewhere != nil {
		t.Errorf("with a network of its own: %+v", got.Elsewhere)
	}
	wantPoints(t, "in", got.In, "-", "1.0")

	// The stack that has the other one's network is deleted.
	m.runs(docker.Container{Name: "browser", ID: "a-third", Stack: "shows", Service: "browser", NetworkMode: "container:tools-app-1"})
	m.round(10 * time.Second)
	wantElsewhere(t, "shared", m.service("shows", "browser").Network.Elsewhere, measurements.Elsewhere{Uses: "container", Container: "tools-app-1", Stack: "tools", Service: "app"})
	if r := m.admin.do("DELETE", "/api/stacks/tools", nil); r.Status >= http.StatusBadRequest {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	wantElsewhere(t, "of a deleted stack", m.service("shows", "browser").Network.Elsewhere, measurements.Elsewhere{Uses: "container", Container: "tools-app-1"})
}

func TestTheNetworksOfTheContainersOfAServiceAreAddedUp(t *testing.T) {
	t.Parallel()
	m := newMeasuredStacks(t)
	const second, onServer = "media-jellyfin-2", "media-jellyfin-3"
	m.runs(docker.Container{Name: second, Stack: "media", Service: "jellyfin"})
	m.runs(docker.Container{Name: onServer, Stack: "media", Service: "jellyfin", NetworkMode: "host"})
	m.uses(onServer, docker.Usage{CPU: 1, SystemCPU: 1, Memory: 100})
	m.carried(second, 0, 0)
	m.carries(jellyfin, 0, 0)
	m.carried(second, 100, 10)
	m.carries(jellyfin, 200, 20)
	// One that does not answer leaves a gap: without it, the sum would drop.
	m.silent(second)
	m.carries(jellyfin, 300, 30)
	// One on the server's network has no figure, and never will.
	m.silent(onServer)
	m.carried(second, 300, 30)
	m.carries(jellyfin, 400, 40)
	got := m.service("media", "jellyfin").Network
	wantPoints(t, "in", got.In, "-", "30.0", "-", "20.0")
	wantPoints(t, "out", got.Out, "-", "3.0", "-", "2.0")
	if got.Elsewhere != nil {
		t.Errorf("elsewhere: %+v", got.Elsewhere)
	}
}
