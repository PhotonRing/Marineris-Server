package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
)

func newSMBShare(name, password string) map[string]any {
	return map[string]any{"name": name, "kind": "SMB", "new": true, "server": "nas", "folder": "films", "user": "media", "password": password, "uid": "1000", "gid": "1000", "read_only": false, "options": ""}
}

// The password typed in the form goes to .env, and nothing tells it from there on:
// created, changed, refused, deployed, failing.
func TestThePasswordOfAShareGoesToDotEnv(t *testing.T) {
	t.Parallel()
	e, admin := updateEnvOf(t, appCompose, 1, staysUp, staysUp)
	mustDo(t, admin, "PUT", "/api/stacks/blog", map[string]any{"name": "blog", "compose": appCompose, "env": "# mine\nTZ=x"})
	stored := func() (compose, env string) {
		body := admin.do("GET", "/api/stacks/blog", nil).Body
		return body["compose"].(string), body["env"].(string)
	}
	path, form, _ := serviceForm(t, admin, "blog")
	form["mounts"] = []any{map[string]any{"type": "volume", "source": "films", "target": "/films"}}

	form["shares"] = []any{newSMBShare("films", "Zebra1,ro")}
	r := admin.do("PUT", path, form)
	if details, _ := r.Body["details"].(map[string]any); r.Status != http.StatusBadRequest || details["field"] != "shares.0.password" {
		t.Fatalf("a password that Docker cuts: %d %s", r.Status, r.Raw)
	}
	if compose, env := stored(); compose != appCompose || env != "# mine\nTZ=x" {
		t.Fatalf("something was saved:\n%s%s", compose, env)
	}

	form["shares"] = []any{newSMBShare("films", `Zebra1 "$x,Tail2`)}
	mustDo(t, admin, "PUT", path, form)
	compose, env := stored()
	if !strings.Contains(compose, `o: "username=media,password=${FILMS_PASSWORD},uid=1000,gid=1000,nosuid,nodev"`) || strings.Contains(compose, "Zebra1") {
		t.Fatalf("compose.yaml:\n%s", compose)
	}
	if want := "# mine\nTZ=x\nFILMS_PASSWORD='Zebra1 \"$x,,Tail2'\n"; env != want {
		t.Fatalf(".env:\n%s", env)
	}
	if st, err := e.store.GetStack(t.Context(), "blog"); err != nil || strings.Contains(st.Env, "Zebra1") {
		t.Fatalf("the database: %v %v", st, err)
	}
	if r := admin.do("PUT", path, form); r.Status != http.StatusConflict || r.code() != "stack_changed" {
		t.Fatalf("an older form: %d %s", r.Status, r.Raw)
	}

	read := func() map[string]any {
		return admin.do("GET", "/api/stacks/blog/services", nil).Body["shares"].([]any)[0].(map[string]any)
	}
	share := read()
	if _, told := share["password"]; told || share["has_password"] != true || share["password_in_file"] != false || share["user"] != "media" {
		t.Fatalf("the share: %v", share)
	}
	if readers, _ := admin.do("GET", "/api/stacks/blog/services", nil).Body["env_file_readers"].([]any); readers == nil || len(readers) != 0 {
		t.Errorf("services that read .env: %v", readers)
	}
	delete(share, "used_by")
	change := func(password string, deploy bool) resp {
		share["password"] = password
		version := admin.do("GET", "/api/stacks/blog", nil).Body["version"]
		return admin.do("PUT", path, map[string]any{"version": version, "shares": []any{share}, "deploy": deploy})
	}
	share["read_only"] = true
	if r := change("", false); r.Status != http.StatusOK {
		t.Fatalf("without a password: %d %s", r.Status, r.Raw)
	}
	changed, sameEnv := stored()
	if sameEnv != env || changed == compose {
		t.Errorf("without a password:\n%s%s", changed, sameEnv)
	}
	if r := change("Yak22", true); r.Status != http.StatusOK {
		t.Fatalf("another password: %d %s", r.Status, r.Raw)
	}
	if compose, env = stored(); compose != changed || env != "# mine\nTZ=x\nFILMS_PASSWORD=\"Yak22\"\n" {
		t.Errorf("another password:\n%s%s", compose, env)
	}

	// Docker still has the volume of before, and quotes its options.
	failure := mountError("username=media,password=********,,Tail2,uid=1000 (Xenops3)")
	e.engine.mu.Lock()
	e.engine.replaceErr[older], e.engine.replaceErr[newer] = failure, failure
	e.engine.mu.Unlock()
	e.docker.mu.Lock()
	e.docker.volumes = []docker.Volume{{Name: "blog_films", Driver: "local", Stack: "blog", Options: stacks.DeclaredOptions([]byte(changed), []byte(sameEnv))[1]}}
	e.docker.mu.Unlock()
	if r := change("Xenops3", true); r.Status != http.StatusBadGateway || !strings.Contains(string(r.Raw), "********") {
		t.Errorf("a share that fails: %d %s", r.Status, r.Raw)
	}
	admin.do("POST", "/api/stacks/blog/deploy", nil)
	e.wantNowhere(admin, "Zebra1", "Tail2", "Yak22", "Xenops3")
}

// The Owner alone changes the password of a share of a locked stack, and other
// Users do not reach it.
func TestThePasswordOfALockedStackIsTheOwners(t *testing.T) {
	t.Parallel()
	_, owner, bob := acceptEnv(t)
	mustAccept(t, owner, "home")
	path, form, _ := serviceForm(t, bob, "home")
	form["shares"] = []any{newSMBShare("films", "Zebra1")}
	if r := bob.do("PUT", path, form); r.Status != http.StatusForbidden || r.code() != "stack_locked" {
		t.Fatalf("another Administrator: %d %s", r.Status, r.Raw)
	}
	mustDo(t, owner, "PUT", path, form)
	if got := policyOf(t, owner, "home"); got != "accepted" {
		t.Errorf("after the Owner's change: %s", got)
	}
}
