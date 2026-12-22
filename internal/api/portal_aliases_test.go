package api

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
)

const (
	rejoined  = "leave marineris-caddy\n" + joined
	joined    = "join marineris-caddy as marineris-caddy caddy auth.example.com"
	recreated = "marineris-caddy caddy"
)

// aliasEnv is a server with an enabled OIDC client, whose Caddy has its alias.
func aliasEnv(t *testing.T) (e *env, owner *client, clientPath string) {
	t.Helper()
	e, owner, domain := oidcEnv(t)
	clientPath, _ = mustCreateClient(t, owner, cloudClient(domain, nil))
	if got := e.networkCalls(); got != rejoined {
		t.Fatalf("the first client: %q", got)
	}
	return e, owner, clientPath
}

// caddyHas sets the names Caddy has on the apps network.
func (e *env) caddyHas(names string) {
	e.docker.mu.Lock()
	defer e.docker.mu.Unlock()
	e.docker.caddyAt = docker.AppsEndpoint{Joined: true, Aliases: strings.Fields(names)}
}

// checkAliases runs the check of housekeeping and compares its Docker calls.
func (e *env) checkAliases(step, calls string) {
	e.t.Helper()
	e.configs.CheckPortalAliases(e.t.Context())
	if got := e.networkCalls(); got != calls {
		e.t.Errorf("%s:\n got  %q\n want %q", step, got, calls)
	}
}

// networkAlerts are the alerts of the Dashboard about the apps network.
func networkAlerts(t *testing.T, c *client) string {
	t.Helper()
	r := c.do("GET", "/api/overview", nil)
	if r.Status != 200 {
		t.Fatalf("overview: %d %s", r.Status, r.Raw)
	}
	var out []string
	for _, x := range r.Body["alerts"].([]any) {
		a := x.(map[string]any)
		if m := a["message"].(string); strings.Contains(m, "apps network") {
			out = append(out, a["level"].(string)+": "+m)
		}
	}
	return strings.Join(out, "\n")
}

func TestHousekeepingKeepsThePortalReachable(t *testing.T) {
	t.Parallel()
	e, owner, _ := aliasEnv(t)
	e.checkAliases("correct", "")
	e.caddyHas(recreated)
	e.checkAliases("missing", rejoined)
	e.checkAliases("put back", "")

	// A name Marineris gave for a host that is no longer the portal's.
	st := owner.do("GET", "/api/settings", nil).Body
	delete(st, "setup_complete")
	st["auth_subdomain"] = "login"
	if r := owner.do("PUT", "/api/settings", st); r.Status != 200 {
		t.Fatalf("settings: %d %s", r.Status, r.Raw)
	}
	e.networkCalls()
	e.docker.failLeaves = 1
	st["auth_subdomain"] = "auth"
	if r := owner.do("PUT", "/api/settings", st); r.Status != 200 {
		t.Fatalf("settings: %d %s", r.Status, r.Raw)
	}
	e.networkCalls()
	if !slices.Contains(e.docker.caddyAt.Aliases, "login.example.com") {
		t.Fatal("Caddy has no stale name; the test proves nothing")
	}
	e.checkAliases("stale", rejoined)
	if got := networkAlerts(t, owner); got != "" {
		t.Errorf("alert: %s", got)
	}
}

func TestStartupPutsTheAliasesBack(t *testing.T) {
	t.Parallel()
	e, _, _ := aliasEnv(t)
	e.caddyHas(recreated)
	if err := e.configs.ApplyAll(t.Context(), "system", "startup"); err != nil {
		t.Fatal(err)
	}
	if got := e.networkCalls(); got != rejoined {
		t.Errorf("at start-up: %q", got)
	}
}

func TestWithoutAClientCaddysNetworkIsNotChecked(t *testing.T) {
	t.Parallel()
	e, owner, path := aliasEnv(t)
	if r := owner.do("DELETE", path, nil); r.Status != 200 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	e.caddyHas(recreated)
	e.checkAliases("recreated", "")
	e.docker.caddyAt = docker.AppsEndpoint{}
	e.checkAliases("taken off by someone else", "")
	if got := networkAlerts(t, owner); got != "" {
		t.Errorf("alert: %s", got)
	}
}

// While Caddy is off the apps network, Administrators are told until it is back.
func TestAFailedJoinIsShownAndRetried(t *testing.T) {
	t.Parallel()
	e, owner, path := aliasEnv(t)
	bob := e.signedIn("bob") // an Administrator, not the Owner
	e.caddyHas(recreated)
	e.docker.failJoins = -1
	e.checkAliases("joins that fail", rejoined+"\n"+joined+"\n"+joined)
	for _, c := range []*client{owner, bob} {
		if got := networkAlerts(t, c); !strings.HasPrefix(got, "error: ") || !strings.Contains(got, "no route to a container works") || !strings.Contains(got, "the daemon is busy") {
			t.Errorf("alert: %q", got)
		}
	}
	e.checkAliases("still failing", joined+"\n"+joined+"\n"+joined)
	if n := strings.Count(e.log.String(), "could not rejoin the apps network"); n != 1 {
		t.Errorf("the same failure is %d times in the log", n)
	}

	// Not knowing any more does not hide it.
	e.docker.endpointErr = errors.New("no answer")
	e.checkAliases("Docker does not answer", "")
	if got := networkAlerts(t, owner); !strings.Contains(got, "no route to a container works") {
		t.Errorf("alert: %q", got)
	}
	e.docker.endpointErr = nil

	// Marineris took Caddy off: it brings it back, whatever becomes of the client.
	if r := owner.do("DELETE", path, nil); r.Status != 200 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	e.networkCalls()
	if networkAlerts(t, owner) == "" {
		t.Error("the alert went with the client")
	}
	e.docker.failJoins = 1
	e.checkAliases("a join that fails once", joined+"\n"+joined)
	if got := networkAlerts(t, owner); got != "" || !e.docker.caddyAt.Joined {
		t.Errorf("Caddy is back: %v, alert: %q", e.docker.caddyAt.Joined, got)
	}
	e.docker.caddyAt = docker.AppsEndpoint{}
	e.checkAliases("later taken off by someone else", "")
}

func TestAFailedLeaveIsShownAndRetried(t *testing.T) {
	t.Parallel()
	e, owner, _ := aliasEnv(t)
	e.caddyHas(recreated)
	e.docker.failLeaves = 1
	e.checkAliases("a leave that fails", "leave marineris-caddy")
	if got := networkAlerts(t, owner); !strings.HasPrefix(got, "error: ") || !strings.Contains(got, "could not leave the apps network") || strings.Contains(got, "no route") {
		t.Errorf("alert: %q", got)
	}
	e.checkAliases("the next check", rejoined)
	if got := networkAlerts(t, owner); got != "" {
		t.Errorf("alert once fixed: %q", got)
	}

	// Docker reports a failure, but Caddy has left.
	e.caddyHas(recreated)
	e.docker.failLeaves, e.docker.leftAnyway = 1, true
	e.checkAliases("a leave that fails after the fact", rejoined)
	if got := networkAlerts(t, owner); got != "" || !e.docker.caddyAt.Joined {
		t.Errorf("Caddy is back: %v, alert: %q", e.docker.caddyAt.Joined, got)
	}
}

func TestAliasesThatCannotBeReadAreShown(t *testing.T) {
	t.Parallel()
	e, owner, _ := aliasEnv(t)
	e.docker.endpointErr = errors.New("no such container")
	e.checkAliases("unknown", "")
	if got := networkAlerts(t, owner); !strings.HasPrefix(got, "error: ") || !strings.Contains(got, "no such container") {
		t.Errorf("alert: %q", got)
	}
	e.docker.endpointErr = nil
	e.checkAliases("known again", "")
	if got := networkAlerts(t, owner); got != "" {
		t.Errorf("alert once known: %q", got)
	}
}
