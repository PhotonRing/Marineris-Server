package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
)

const (
	twoServices       = "services:\n  app: {image: 'x:1'}\n  db: {image: 'y:1'}\n"
	twoServicesUnsafe = "services:\n  app: {image: 'x:1', privileged: true}\n  db: {image: 'y:1'}\n"
	twoServicesWorse  = "services:\n  app: {image: 'x:1', privileged: true, pid: host}\n  db: {image: 'y:1'}\n"
)

// automaticEnv has the stack "home" of two services, without unsafe settings.
func automaticEnv(t *testing.T) (e *env, owner, bob *client) {
	t.Helper()
	e, owner, bob = acceptEnv(t)
	mustSaveStack(t, bob, twoServices, "")
	return e, owner, bob
}

func choose(c *client, stack, service string, on bool) resp {
	return c.do("PUT", "/api/stacks/"+stack+"/services/"+service+"/automatic", map[string]any{"automatic": on})
}

func mustChoose(t *testing.T, c *client, service string, on bool) {
	t.Helper()
	if r := choose(c, "home", service, on); r.Status != http.StatusOK || r.Body["automatic"] != on {
		t.Fatalf("choose %s: %d %s", service, r.Status, r.Raw)
	}
}

// automatic lists the services of a stack that are shown as chosen.
func automatic(t *testing.T, c *client, stack string) string {
	t.Helper()
	out := []string{}
	for _, v := range mustDo(t, c, "GET", "/api/stacks/"+stack+"/services", nil).Body["services"].([]any) {
		if v := v.(map[string]any); v["automatic"] == true {
			out = append(out, fmt.Sprint(v["name"]))
		}
	}
	return strings.Join(out, " ")
}

func wantAutomatic(t *testing.T, c *client, when, want string) {
	t.Helper()
	if got := automatic(t, c, "home"); got != want {
		t.Errorf("%s: %q are automatic, want %q", when, got, want)
	}
}

// saved stores the file of "home" and returns the services the answer says are
// no longer automatic.
func saved(t *testing.T, c *client, compose, env string) string {
	t.Helper()
	return automaticOff(mustDo(t, c, "PUT", "/api/stacks/home", stackBody(compose, env)))
}

func automaticOff(r resp) string {
	off, _ := r.Body["automatic_off"].([]any)
	return strings.Trim(fmt.Sprint(off), "[]")
}

func TestAServiceIsAutomaticOnlyOnceChosen(t *testing.T) {
	t.Parallel()
	e, _, bob := automaticEnv(t)
	wantAutomatic(t, bob, "at first", "")
	mustChoose(t, bob, "app", true)
	mustChoose(t, bob, "app", true)
	wantAutomatic(t, bob, "chosen", "app")
	third := twoServices + "  cache: {image: 'z:1'}\n"
	if off := saved(t, bob, third, ""); off != "" {
		t.Errorf("a service was added: %q off", off)
	}
	wantAutomatic(t, bob, "with a service added", "app")

	mustDo(t, bob, "POST", "/api/stacks/home/rename", map[string]any{"name": "house"})
	if got := automatic(t, bob, "house"); got != "app" {
		t.Errorf("renamed: %q", got)
	}
	mustDo(t, bob, "POST", "/api/stacks/house/rename", map[string]any{"name": "home"})

	// The answer is about unsafe settings only: whoever removes a service knows.
	if off := saved(t, bob, "services:\n  db: {image: 'y:1'}\n", ""); off != "" {
		t.Errorf("a service was removed: %q off", off)
	}
	saved(t, bob, twoServices, "")
	wantAutomatic(t, bob, "a service added again", "")

	mustChoose(t, bob, "db", true)
	mustChoose(t, bob, "app", true)
	mustChoose(t, bob, "app", false)
	mustChoose(t, bob, "app", false)
	wantAutomatic(t, bob, "one no longer chosen", "db")
	mustDo(t, bob, "DELETE", "/api/stacks/home", nil)
	mustDo(t, bob, "POST", "/api/stacks", stackBody(twoServices, ""))
	wantAutomatic(t, bob, "a stack added again", "")

	want := []string{
		"bob home/app off", "bob home/app on", "bob home/db on",
		"Marineris home/app off: the stack no longer has this service", "bob home/app on",
	}
	if got := e.audited("stack.service.automatic", "%[1]s %[3]s %[5]s"); !slices.Equal(got, want) {
		t.Errorf("audit log: %q", got)
	}
}

func TestAChoiceNeedsAServiceAndAnAnswer(t *testing.T) {
	t.Parallel()
	_, _, bob := automaticEnv(t)
	for name, tc := range map[string]struct {
		path string
		body any
		want int
	}{
		"no such service": {"/api/stacks/home/services/other/automatic", map[string]any{"automatic": true}, http.StatusNotFound},
		"no such stack":   {"/api/stacks/other/services/app/automatic", map[string]any{"automatic": true}, http.StatusNotFound},
		"no answer":       {"/api/stacks/home/services/app/automatic", map[string]any{}, http.StatusBadRequest},
	} {
		if r := bob.do("PUT", tc.path, tc.body); r.Status != tc.want {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
	wantAutomatic(t, bob, "afterwards", "")
}

// usesVault uses the volume of the stack "vault": once that one is locked, it is
// an unsafe setting that no save brought.
const usesVault = "services:\n  app: {image: 'x:1', volumes: ['v:/v']}\n  db: {image: 'y:1'}\nvolumes: {v: {external: true, name: vault_data}}\n"

func lockVault(t *testing.T, owner, bob *client) {
	t.Helper()
	mustDo(t, bob, "POST", "/api/stacks", map[string]any{"name": "vault",
		"compose": "services: {a: {image: x, privileged: true, volumes: ['data:/data']}}\nvolumes: {data: {}}\n"})
	mustAccept(t, owner, "vault")
}

// docs/adr/0004: every role against every state of a stack.
func TestWhoChoosesTheAutomaticUpdates(t *testing.T) {
	t.Parallel()
	save := func(compose string) func(*testing.T, *env, *client, *client) {
		return func(t *testing.T, _ *env, _, bob *client) { mustSaveStack(t, bob, compose, "") }
	}
	for name, tc := range map[string]struct {
		prepare   func(t *testing.T, e *env, owner, bob *client)
		policy    string
		ownerOnly bool
	}{
		"clear":   {save(twoServices), "clear", false},
		"waiting": {save(twoServicesUnsafe), "waiting", true},
		"accepted": {func(t *testing.T, _ *env, owner, bob *client) {
			mustSaveStack(t, bob, twoServicesUnsafe, "")
			mustAccept(t, owner, "home")
		}, "accepted", true},
		"accepted, then another setting": {func(t *testing.T, _ *env, owner, bob *client) {
			mustSaveStack(t, bob, twoServicesUnsafe, "")
			mustAccept(t, owner, "home")
			mustSaveStack(t, owner, twoServicesWorse, "")
		}, "waiting", true},
		"accepted, then the setting removed": {func(t *testing.T, _ *env, owner, bob *client) {
			mustSaveStack(t, bob, twoServicesUnsafe, "")
			mustAccept(t, owner, "home")
			mustSaveStack(t, owner, twoServices, "")
		}, "clear", false},
		"refused": {save("services:\n  app: {image: 'x:1', volumes: ['/etc:/x']}\n"), "refused", false},
		"refused, with an unsafe setting": {
			save("services:\n  app: {image: 'x:1', volumes: ['/etc:/x'], privileged: true}\n"), "refused", true,
		},
		"unsafe since another stack was accepted": {func(t *testing.T, _ *env, owner, bob *client) {
			mustSaveStack(t, bob, usesVault, "")
			lockVault(t, owner, bob)
		}, "waiting", true},
		"Docker does not answer": {func(_ *testing.T, e *env, _, _ *client) {
			e.stacks.server = projectDocker{err: errors.New("connection refused")}
		}, "refused", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, owner, bob := automaticEnv(t)
			e.addUser("dave", store.GroupAdmins, store.GroupProxyAdmins)
			tc.prepare(t, e, owner, bob)
			if p := policyOf(t, owner, "home"); p != tc.policy {
				t.Fatalf("policy: %s", p)
			}
			refused := 0
			for _, role := range []struct {
				who string
				may bool
			}{{testUser, true}, {"bob", !tc.ownerOnly}, {"dave", !tc.ownerOnly}} {
				c := owner
				if role.who != testUser {
					c = e.signedIn(role.who)
				}
				if got := mustDo(t, c, "GET", "/api/stacks/home/services", nil).Body["may_choose_automatic"]; got != role.may {
					t.Errorf("%s: may choose: %v", role.who, got)
				}
				// Neither on nor off.
				for _, on := range []bool{true, false} {
					before := automatic(t, owner, "home")
					r := choose(c, "home", "app", on)
					if role.may {
						if r.Status != http.StatusOK {
							t.Errorf("%s, %v: %d %s", role.who, on, r.Status, r.Raw)
						}
						continue
					}
					refused++
					if r.Status != http.StatusForbidden || r.code() != "stack_unsafe" || !strings.Contains(string(r.Raw), "only the Owner") {
						t.Errorf("%s, %v: %d %s", role.who, on, r.Status, r.Raw)
					}
					if after := automatic(t, owner, "home"); after != before {
						t.Errorf("%s, %v: changed from %q to %q", role.who, on, before, after)
					}
				}
				if role.who == testUser { // for the others to try to turn off
					mustChoose(t, owner, "app", true)
				}
			}
			if r := choose(e.signedIn("carol"), "home", "app", true); r.Status != http.StatusForbidden {
				t.Errorf("a User: %d %s", r.Status, r.Raw)
			}
			if r := choose(e.localClient(), "home", "app", true); r.Status != http.StatusUnauthorized {
				t.Errorf("nobody: %d %s", r.Status, r.Raw)
			}
			if got := e.audited("stack_unsafe", "%[1]s %[3]s"); len(got) != refused {
				t.Errorf("refusals in the audit log: %q", got)
			}
		})
	}
}

func TestTheFirstUnsafeSettingTurnsAutomaticUpdatesOff(t *testing.T) {
	t.Parallel()
	const fromEnv = "services:\n  app: {image: 'x:1', privileged: $P}\n  db: {image: 'y:1'}\n"
	for name, tc := range map[string]struct {
		before string
		change func(c *client) resp
	}{
		"in the file": {twoServices, func(c *client) resp { return c.do("PUT", "/api/stacks/home", stackBody(twoServicesUnsafe, "")) }},
		"from .env":   {fromEnv, func(c *client) resp { return c.do("PUT", "/api/stacks/home", stackBody(fromEnv, "P=true")) }},
		"with a service": {twoServices, func(c *client) resp {
			return c.do("PUT", "/api/stacks/home/services/app", map[string]any{"deploy": true,
				"mounts": []map[string]any{{"type": "bind", "source": "/srv/marineris-test/stacks/other", "target": "/x"}}})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, owner, bob := automaticEnv(t)
			if r := bob.do("PUT", "/api/stacks/home", stackBody(tc.before, "P=false")); r.Body["policy"] != "clear" {
				t.Fatalf("before: %s", r.Raw)
			}
			mustChoose(t, bob, "app", true)
			mustChoose(t, bob, "db", true)
			r := tc.change(bob)
			if r.Status != http.StatusOK || r.Body["policy"] != "waiting" || automaticOff(r) != "app db" {
				t.Fatalf("%d %s", r.Status, r.Raw)
			}
			wantAutomatic(t, bob, "afterwards", "")
			want := "Marineris home/%s true off: the stack has an unsafe setting"
			if got := e.audited("stack.service.automatic", "%[1]s %[3]s %[4]v %[5]s"); !slices.Contains(got, fmt.Sprintf(want, "app")) || !slices.Contains(got, fmt.Sprintf(want, "db")) {
				t.Errorf("audit log: %q", got)
			}

			// What the Owner chooses knowingly stays: at the acceptance too.
			mustChoose(t, owner, "db", true)
			if r := mustDo(t, owner, "POST", "/api/stacks/home/accept", shown(t, owner, "home")); automaticOff(r) != "" {
				t.Errorf("accepted: %s", r.Raw)
			}
			wantAutomatic(t, bob, "accepted", "db")
		})
	}
}

func TestOnlyTheFirstUnsafeSettingTurnsThemOff(t *testing.T) {
	t.Parallel()
	_, owner, bob := automaticEnv(t)
	mustSaveStack(t, bob, twoServicesUnsafe, "")
	mustChoose(t, owner, "app", true)
	mustAccept(t, owner, "home")
	if off := saved(t, owner, twoServicesWorse, ""); off != "" {
		t.Errorf("another unsafe setting: %q off", off)
	}
	wantAutomatic(t, bob, "with another unsafe setting", "app")
	if off := saved(t, owner, "services: [", ""); off != "" {
		t.Errorf("a file that cannot be read: %q off", off)
	}
	saved(t, owner, twoServicesWorse, "")
	wantAutomatic(t, bob, "after a file that cannot be read", "app")
	saved(t, owner, twoServices, "")
	wantAutomatic(t, bob, "without any", "app")
	if off := saved(t, bob, twoServicesUnsafe, ""); off != "app" {
		t.Errorf("a first unsafe setting again: %q off", off)
	}
	wantAutomatic(t, bob, "with a first one again", "")
}

// A save that could not be checked does not hide the first unsafe setting.
func TestAnUncheckedSaveDoesNotKeepTheChoices(t *testing.T) {
	t.Parallel()
	e, _, bob := automaticEnv(t)
	mustChoose(t, bob, "app", true)
	answers := e.stacks.server
	e.stacks.server = projectDocker{err: errors.New("connection refused")}
	if off := saved(t, bob, twoServices, "A=1"); off != "" {
		t.Errorf("Docker silent, nothing unsafe: %q off", off)
	}
	if off := saved(t, bob, twoServicesUnsafe, ""); off != "app" {
		t.Errorf("Docker silent, unsafe: %q off", off)
	}
	e.stacks.server = answers
	wantAutomatic(t, bob, "afterwards", "")
}

// What the server has can make a stack unsafe without a save.
func TestAStackThatBecomesUnsafeByItselfHasNoAutomaticUpdates(t *testing.T) {
	t.Parallel()
	_, owner, bob := automaticEnv(t)
	mustSaveStack(t, bob, usesVault, "")
	mustChoose(t, bob, "app", true)
	mustChoose(t, bob, "db", true)
	lockVault(t, owner, bob)
	wantAutomatic(t, bob, "once the other stack is locked", "")
	r := mustDo(t, owner, "POST", "/api/stacks/home/accept", shown(t, owner, "home"))
	if automaticOff(r) != "app db" {
		t.Errorf("the acceptance: %s", r.Raw)
	}
	wantAutomatic(t, bob, "accepted", "")
	mustChoose(t, owner, "db", true)
	wantAutomatic(t, bob, "chosen by the Owner", "db")
}

// The choice arrives while the acceptance is under way, and waits for its turn.
func TestAChoiceDuringAnAcceptanceIsTheOwners(t *testing.T) {
	t.Parallel()
	e, owner, bob := acceptEnv(t)
	body := shown(t, owner, "home")
	answer := make(chan resp, 1)
	e.stacks.server = &hookedDocker{onList: func() { go func() { answer <- choose(bob, "home", "app", true) }() }}
	mustDo(t, owner, "POST", "/api/stacks/home/accept", body)
	if r := <-answer; r.code() != "stack_unsafe" {
		t.Errorf("%d %s", r.Status, r.Raw)
	}
	wantAutomatic(t, owner, "afterwards", "")
}

func TestAnImageThatNeverHasAnUpdateIsNotAutomatic(t *testing.T) {
	t.Parallel()
	_, _, bob := automaticEnv(t)
	mustChoose(t, bob, "app", true)
	mustSaveStack(t, bob, "services:\n  app: {image: 'x:1', pull_policy: never}\n  db: {image: 'y@sha256:"+strings.Repeat("a", 64)+"'}\n", "")
	wantAutomatic(t, bob, "pinned", "")
	for _, v := range mustDo(t, bob, "GET", "/api/stacks/home/services", nil).Body["services"].([]any) {
		name := fmt.Sprint(v.(map[string]any)["name"])
		if v.(map[string]any)["pinned"] != true {
			t.Errorf("%s is not shown as pinned", name)
		}
		if r := choose(bob, "home", name, true); r.Status != http.StatusConflict || r.code() != "pinned" {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
		mustChoose(t, bob, name, false)
	}
}

// Handing the server over hands the choice over.
func TestTheChoiceFollowsTheOwnership(t *testing.T) {
	t.Parallel()
	e, owner, bob := acceptEnv(t)
	mustChoose(t, owner, "app", true)
	if err := e.store.TransferOwnership(t.Context(), e.userID(testUser), e.userID("bob")); err != nil {
		t.Fatal(err)
	}
	wantAutomatic(t, bob, "handed over", "app")
	if r := choose(owner, "home", "app", false); r.code() != "stack_unsafe" {
		t.Errorf("the former Owner: %d %s", r.Status, r.Raw)
	}
	mustChoose(t, bob, "app", false)
}
