package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/store"
)

const usbCompose = `services:
  app:
    image: x:1
    devices: ["${DEVICE}:/dev/ttyUSB0"]
    privileged: true
`

// acceptEnv is usersEnv with a stack "home" written by bob, which waits for
// the Owner.
func acceptEnv(t *testing.T) (e *env, owner, bob *client) {
	t.Helper()
	e = usersEnv(t)
	owner, bob = e.signedIn(testUser), e.signedIn("bob")
	r := bob.do("POST", "/api/stacks", stackBody(usbCompose, "DEVICE=/dev/ttyACM0"))
	if r.Status != 200 || r.Body["policy"] != "waiting" || len(r.Body["findings"].([]any)) != 2 {
		t.Fatalf("saved by an Administrator: %d %s", r.Status, r.Raw)
	}
	return e, owner, bob
}

func stackBody(compose, env string) map[string]any {
	return map[string]any{"name": "home", "compose": compose, "env": env}
}

// shown is the request that accepts what a stack's page shows.
func shown(t *testing.T, c *client, name string) map[string]any {
	t.Helper()
	r := c.do("GET", "/api/stacks/"+name, nil)
	if r.Status != 200 {
		t.Fatalf("open %s: %d %s", name, r.Status, r.Raw)
	}
	list := []map[string]any{}
	for _, f := range r.Body["findings"].([]any) {
		f := f.(map[string]any)
		if f["level"] == "unsafe" {
			list = append(list, map[string]any{"service": f["service"], "setting": f["setting"], "value": f["value"]})
		}
	}
	return map[string]any{"version": r.Body["version"], "settings": list}
}

func policyOf(t *testing.T, c *client, name string) string {
	t.Helper()
	return fmt.Sprint(c.do("GET", "/api/stacks/"+name, nil).Body["policy"])
}

func mustAccept(t *testing.T, owner *client, name string) {
	t.Helper()
	if r := owner.do("POST", "/api/stacks/"+name+"/accept", shown(t, owner, name)); r.Status != 200 || r.Body["policy"] != "accepted" {
		t.Fatalf("accept %s: %d %s", name, r.Status, r.Raw)
	}
}

func mustSaveStack(t *testing.T, c *client, compose, env string) {
	t.Helper()
	if r := c.do("PUT", "/api/stacks/home", stackBody(compose, env)); r.Status != 200 {
		t.Fatalf("save: %d %s", r.Status, r.Raw)
	}
}

func TestOnlyTheOwnerAcceptsAnUnsafeStack(t *testing.T) {
	t.Parallel()
	e, owner, bob := acceptEnv(t)
	e.addUser("dave", store.GroupAdmins, store.GroupProxyAdmins)
	body := shown(t, bob, "home")
	for _, name := range []string{"bob", "dave"} {
		if r := e.signedIn(name).do("POST", "/api/stacks/home/accept", body); !refused(r) {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
	stale := e.autheliaClient(testUser)
	stale.do("GET", "/api/auth/session", nil)
	if r := stale.do("POST", "/api/stacks/home/accept", body); r.Status != 403 || r.code() != "reauth_required" {
		t.Errorf("without step-up: %d %s", r.Status, r.Raw)
	}

	// Until then nobody deploys it, by any way.
	for _, path := range []string{"/deploy", "/update", "/services/app/recreate", "/services/app/update"} {
		r := owner.do("POST", "/api/stacks/home"+path, nil)
		if r.Status != 422 || r.code() != "waits_for_owner" || !strings.Contains(string(r.Raw), `"setting":"privileged"`) {
			t.Errorf("%s before: %d %s", path, r.Status, r.Raw)
		}
	}
	if r := owner.do("POST", "/api/stacks/home/rename", map[string]any{"name": "house"}); r.Status != 422 || r.code() != "waits_for_owner" {
		t.Errorf("rename before: %d %s", r.Status, r.Raw)
	}
	if got := reached(e); slices.ContainsFunc(got, func(c string) bool { return strings.HasSuffix(c, ":home") }) {
		t.Fatalf("reached Docker: %v", got)
	}

	mustAccept(t, owner, "home")
	for _, path := range []string{"/deploy", "/services/app/recreate"} {
		if r := bob.do("POST", "/api/stacks/home"+path, nil); r.Status != 200 {
			t.Errorf("%s after: %d %s", path, r.Status, r.Raw)
		}
	}
}

func TestAcceptingWhatWasNotShownIsAConflict(t *testing.T) {
	t.Parallel()
	_, owner, bob := acceptEnv(t)
	accept := func(body map[string]any) resp { return owner.do("POST", "/api/stacks/home/accept", body) }
	conflict := func(what string, r resp) {
		t.Helper()
		if r.Status != 409 || r.code() != "stack_changed" {
			t.Errorf("%s: %d %s", what, r.Status, r.Raw)
		}
		if p := policyOf(t, owner, "home"); p != "waiting" {
			t.Errorf("%s: the stack is %s", what, p)
		}
	}
	seen := shown(t, owner, "home")
	mustSaveStack(t, bob, strings.Replace(usbCompose, "x:1", "y:1", 1), "DEVICE=/dev/ttyACM0")
	conflict("another image", accept(seen))

	seen = shown(t, owner, "home")
	mustSaveStack(t, bob, usbCompose, "DEVICE=/dev/ttyACM0\nMODE=other")
	conflict("another .env", accept(seen))

	seen = shown(t, owner, "home")
	seen["settings"] = seen["settings"].([]map[string]any)[:1]
	conflict("a shorter list", accept(seen))
	list := seen["settings"].([]map[string]any)
	seen["settings"] = append(list, list...)
	conflict("the same entry twice", accept(seen))
	conflict("nothing", accept(map[string]any{}))

	// The order of the list does not matter.
	seen = shown(t, owner, "home")
	slices.Reverse(seen["settings"].([]map[string]any))
	if r := accept(seen); r.Status != 200 {
		t.Errorf("reversed: %d %s", r.Status, r.Raw)
	}
}

func TestOnlyWhatIsUnsafeIsAccepted(t *testing.T) {
	t.Parallel()
	_, owner, bob := acceptEnv(t)
	mustSaveStack(t, bob, usbCompose+"    volumes: ['/etc:/x']\n", "DEVICE=/dev/ttyACM0")
	if r := owner.do("POST", "/api/stacks/home/accept", shown(t, owner, "home")); r.Status != 422 || r.code() != "policy" {
		t.Errorf("with a refused setting: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("POST", "/api/stacks/home/deploy", nil); r.Status != 422 || r.code() != "policy" {
		t.Errorf("deploy: %d %s", r.Status, r.Raw)
	}
	mustSaveStack(t, bob, namedCompose, "")
	if r := owner.do("POST", "/api/stacks/home/accept", shown(t, owner, "home")); r.Status != 400 {
		t.Errorf("with nothing to accept: %d %s", r.Status, r.Raw)
	}
}

func TestAnAcceptanceHoldsForItsExactSetting(t *testing.T) {
	t.Parallel()
	_, owner, _ := acceptEnv(t)
	const env = "DEVICE=/dev/ttyACM0"
	mustAccept(t, owner, "home")
	save := func(what, compose, env, want string) {
		t.Helper()
		mustSaveStack(t, owner, compose, env)
		if p := policyOf(t, owner, "home"); p != want {
			t.Errorf("%s: %s, want %s", what, p, want)
		}
	}
	save("another image", strings.Replace(usbCompose, "x:1", "x:2", 1), env, "accepted")
	save("another value from .env", usbCompose, "DEVICE=/dev/sda", "waiting")
	// What did not change stays accepted; what left has to be accepted again.
	r := owner.do("GET", "/api/stacks/home", nil)
	if strings.Count(string(r.Raw), `"accepted":true`) != 1 {
		t.Errorf("after a change of value: %s", r.Raw)
	}
	save("the first value again", usbCompose, env, "waiting")
	mustAccept(t, owner, "home")
	save("without privileged", strings.Replace(usbCompose, "    privileged: true\n", "", 1), env, "accepted")
	save("privileged again", usbCompose, env, "waiting")
}

func TestAcceptancesSurviveAHandoverAndARename(t *testing.T) {
	t.Parallel()
	e, owner, bob := acceptEnv(t)
	mustAccept(t, owner, "home")
	if r := handover(owner, e.userID("bob")); r.Status != 200 {
		t.Fatalf("handover: %d %s", r.Status, r.Raw)
	}
	if r := bob.do("POST", "/api/stacks/home/rename", map[string]any{"name": "house"}); r.Status != 200 {
		t.Fatalf("rename: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("POST", "/api/stacks/house/deploy", nil); r.Status != 200 {
		t.Errorf("deploy: %d %s", r.Status, r.Raw)
	}
	// They go with the stack.
	if r := bob.do("DELETE", "/api/stacks/house", nil); r.Status != 200 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	body := stackBody(usbCompose, "DEVICE=/dev/ttyACM0")
	body["name"] = "house"
	if r := bob.do("POST", "/api/stacks", body); r.Status != 200 || r.Body["policy"] != "waiting" {
		t.Errorf("created again: %d %s", r.Status, r.Raw)
	}
}

func TestEditingAServiceSavesWhatWaitsForTheOwner(t *testing.T) {
	t.Parallel()
	e, owner, bob := acceptEnv(t)
	edit := func(body map[string]any) resp { return bob.do("PUT", "/api/stacks/home/services/app", body) }
	r := edit(map[string]any{"image": "x:2", "deploy": true})
	if r.Status != 200 || r.Body["policy"] != "waiting" || r.Body["deployed"] != false || !strings.Contains(fmt.Sprint(r.Body["compose"]), "x:2") {
		t.Fatalf("edit: %d %s", r.Status, r.Raw)
	}
	if got := reached(e); slices.Contains(got, "recreate:home") {
		t.Fatalf("reached Docker: %v", got)
	}
	if r := edit(map[string]any{"image": "x:3", "mounts": []map[string]any{{"type": "bind", "source": "/etc", "target": "/x"}}}); r.Status != 422 || r.code() != "policy" || strings.Contains(string(r.Raw), "privileged") {
		t.Errorf("refused edit: %d %s", r.Status, r.Raw)
	}
	mustAccept(t, owner, "home")
	if r := owner.do("PUT", "/api/stacks/home/services/app", map[string]any{"image": "x:4", "deploy": true}); r.Status != 200 || r.Body["policy"] != "accepted" || r.Body["deployed"] != true {
		t.Errorf("edit once accepted: %d %s", r.Status, r.Raw)
	}
	if got := reached(e); !slices.Contains(got, "recreate:home") {
		t.Errorf("not recreated: %v", got)
	}
}

// The form of a service changes the file its page shows, not one that somebody
// else saved meanwhile.
func TestAServiceIsEditedInTheFileThatWasShown(t *testing.T) {
	t.Parallel()
	_, owner, bob := acceptEnv(t)
	seen := shown(t, owner, "home")["version"]
	other := strings.Replace(usbCompose, "x:1", "y:1", 1)
	mustSaveStack(t, bob, other, "DEVICE=/dev/ttyACM0")
	edit := func(version any) resp {
		return owner.do("PUT", "/api/stacks/home/services/app", map[string]any{"version": version, "restart": "always"})
	}
	if r := edit(seen); r.Status != 409 || r.code() != "stack_changed" {
		t.Errorf("another file: %d %s", r.Status, r.Raw)
	}
	r := owner.do("GET", "/api/stacks/home", nil)
	if r.Body["compose"] != other {
		t.Errorf("stored: %v", r.Body["compose"])
	}
	if r := edit(r.Body["version"]); r.Status != 200 || r.Body["policy"] != "waiting" {
		t.Errorf("the file shown: %d %s", r.Status, r.Raw)
	}
}

// Nor does saving the whole file replace one that its editor did not show.
func TestTheFileThatWasShownIsTheOneReplaced(t *testing.T) {
	t.Parallel()
	_, owner, bob := acceptEnv(t)
	seen := shown(t, owner, "home")["version"]
	save := func(version any) resp {
		body := stackBody(namedCompose, "")
		body["version"] = version
		return owner.do("PUT", "/api/stacks/home", body)
	}
	for what, change := range map[string][2]string{
		"another file": {strings.Replace(usbCompose, "x:1", "y:1", 1), usbEnv},
		"another .env": {usbCompose, usbEnv + "\nOTHER=1"},
	} {
		mustSaveStack(t, bob, change[0], change[1])
		if r := save(seen); r.Status != 409 || r.code() != "stack_changed" {
			t.Errorf("%s: %d %s", what, r.Status, r.Raw)
		}
		if r := owner.do("GET", "/api/stacks/home", nil); r.Body["compose"] != change[0] || r.Body["env"] != change[1] {
			t.Errorf("%s, stored: %s", what, r.Raw)
		}
	}
	if r := save(shown(t, owner, "home")["version"]); r.Status != 200 {
		t.Errorf("the file shown: %d %s", r.Status, r.Raw)
	}
}

// Accepting shows the images too, as they will be pulled.
func TestAStackTellsTheImagesOfItsServices(t *testing.T) {
	t.Parallel()
	_, owner, _ := acceptEnv(t)
	images := func(compose, env string) string {
		t.Helper()
		mustSaveStack(t, owner, compose, env)
		return fmt.Sprint(owner.do("GET", "/api/stacks/home", nil).Body["images"])
	}
	if got := images("services: {b: {image: 'x:${TAG}'}, a: {image: 'y@${TAG}'}}", "TAG=2"); got != "[map[image:y@2 service:a] map[image:x:2 service:b]]" {
		t.Errorf("images %s", got)
	}
	if got := images("services: [", ""); got != "[]" {
		t.Errorf("of a file that cannot be read: %s", got)
	}
}

// The check of an editor tells what is already accepted.
func TestCheckTellsWhatIsAccepted(t *testing.T) {
	t.Parallel()
	_, owner, bob := acceptEnv(t)
	mustAccept(t, owner, "home")
	for name, want := range map[string]string{"home": "accepted", "other": "waiting"} {
		body := stackBody(usbCompose, "DEVICE=/dev/ttyACM0")
		body["name"] = name
		if r := bob.do("POST", "/api/stacks/check", body); r.Status != 200 || r.Body["policy"] != want {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
	if r := bob.do("POST", "/api/stacks/check", map[string]any{"name": "home", "compose": usbCompose, "unsafe_ack": true}); r.Status != 400 {
		t.Errorf("the former flag: %d %s", r.Status, r.Raw)
	}
}

// The audit log says who accepted what. A value written in .env is sealed at
// rest and goes with its stack: the log, which does neither, leaves it out.
func TestAcceptancesAreAudited(t *testing.T) {
	t.Parallel()
	e, owner, _ := acceptEnv(t)
	owner.do("POST", "/api/stacks/home/deploy", nil)
	mustAccept(t, owner, "home")
	got := e.audited("stack.accept", "%[1]s %[2]s %[3]s %[4]v: %[5]s")
	want := testUser + " stack.accept home true: app: devices = (value not in the file); app: privileged = true"
	if !slices.Equal(got, []string{want}) {
		t.Errorf("audit log: %q", got)
	}
	if got := e.audited("stack.deploy", "%[4]v: %[5]s"); !slices.Equal(got, []string{"false: waits for the Owner: app: devices; app: privileged"}) {
		t.Errorf("refusal in the audit log: %q", got)
	}
	for _, q := range []string{"SELECT group_concat(details) FROM audit_log", "SELECT group_concat(acceptances) FROM stacks"} {
		var text string
		if err := e.openDB().QueryRow(q).Scan(&text); err != nil || text == "" || strings.Contains(text, "ttyACM0") {
			t.Errorf("%s: %v %q", q, err, text)
		}
	}
	if strings.Contains(e.log.String(), "ttyACM0") {
		t.Error("the server log holds the value")
	}
}

// A stack changed between the reading of a request and its writing is not
// overwritten, nor accepted.
func TestStackChangesDoNotCross(t *testing.T) {
	t.Parallel()
	e, owner, _ := acceptEnv(t)
	read, err := e.store.GetStack(t.Context(), "home")
	if err != nil {
		t.Fatal(err)
	}
	mustAccept(t, owner, "home")
	next := *read
	next.Compose = namedCompose
	if _, err := e.store.UpdateStack(t.Context(), read, &next, nil, store.SafetyUnknown); !errors.Is(err, store.ErrStackChanged) {
		t.Errorf("written over an acceptance: %v", err)
	}
	read, _ = e.store.GetStack(t.Context(), "home")
	mustSaveStack(t, owner, usbCompose, "DEVICE=/dev/sda")
	next = *read
	if _, err := e.store.UpdateStack(t.Context(), read, &next, nil, store.SafetyUnknown); !errors.Is(err, store.ErrStackChanged) {
		t.Errorf("written over an edit: %v", err)
	}
	next.Name = "house"
	if _, err := e.store.RenameStack(t.Context(), read, &next, nil); !errors.Is(err, store.ErrStackChanged) {
		t.Errorf("renamed over an edit: %v", err)
	}
}

// After the upgrade from 0.2.3, every unsafe setting waits for the Owner.
func TestUpgradeFrom023AsksTheOwnerAgain(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, func(path string) {
		schema, err := os.ReadFile("testdata/schema-0.2.3.sql")
		if err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(string(schema)); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		if _, err := db.Exec(`INSERT INTO users(id, username, password_hash, webauthn_id, created_at, updated_at) VALUES (1, ?, 'h', 'handle', ?, ?);
			INSERT INTO group_members(user_id, group_id) SELECT 1, id FROM groups WHERE name = 'admins';
			INSERT INTO settings(key, value) VALUES ('owner_user_id', '1')`, testUser, now, now); err != nil {
			t.Fatal(err)
		}
		for name, compose := range map[string]string{"home": strings.Replace(usbCompose, "${DEVICE}", "/dev/ttyACM0", 1), "plain": namedCompose, "refused": refusedCompose} {
			if _, err := db.Exec(`INSERT INTO stacks(name, compose, env, unsafe_ack, created_at, updated_at, deployed_at) VALUES (?, ?, '', 1, ?, ?, ?)`, name, compose, now, now, now); err != nil {
				t.Fatal(err)
			}
		}
	})
	if _, err := e.store.UpdateSettings(t.Context(), func(s *store.Settings) error {
		s.SetupComplete, s.ACMEEmail, s.UIHost, s.UIProtectWithAuthelia = true, "ops@example.com", uiHost, true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	owner := e.signedIn(testUser)
	if home, plain := policyOf(t, owner, "home"), policyOf(t, owner, "plain"); home != "waiting" || plain != "clear" {
		t.Errorf("after the upgrade: home %s, plain %s", home, plain)
	}
	if r := owner.do("GET", "/api/stacks", nil); r.Status != http.StatusOK || strings.Contains(string(r.Raw), "unsafe_ack") {
		t.Errorf("list: %d %s", r.Status, r.Raw)
	}
	wantMarks(t, owner, map[string]string{"home": "waiting", "plain": "clear", "refused": "refused"})
	if r := owner.do("POST", "/api/stacks/home/deploy", nil); r.Status != 422 || r.code() != "waits_for_owner" {
		t.Errorf("deploy: %d %s", r.Status, r.Raw)
	}
	e.srv.Wait()
	if got := reached(e); len(got) != 0 {
		t.Errorf("reached Docker: %v", got)
	}
	mustAccept(t, owner, "home")
	if r := owner.do("POST", "/api/stacks/home/deploy", nil); r.Status != 200 {
		t.Errorf("deploy once accepted: %d %s", r.Status, r.Raw)
	}
}
