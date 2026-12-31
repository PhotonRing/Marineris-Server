package api

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
)

// The password of a Network share written by hand is in the file of its stack
// and in .env, and nowhere else.

// shareOf is a stack with an SMB share that waits for the Owner, for "move".
const shareOf = `services:
  app:
    image: ` + appImage + `
    volumes: ["films:/films"]
  db:
    image: ` + dbImage + `
volumes:
  films:
    driver_opts: {type: cifs, device: //nas/films, o: "username=u,password=${SMB},uid=1000,move"}
`

func TestAFindingDoesNotShowThePasswordOfAShare(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	owner, bob := e.signedIn(testUser), e.signedIn("bob")
	mustDo(t, bob, "POST", "/api/stacks/check", stackBody(shareOf, "SMB=Zebra1"))
	mustDo(t, bob, "POST", "/api/stacks", stackBody(shareOf, "SMB=Zebra1"))
	if got := shown(t, owner, "home")["settings"].([]map[string]any); len(got) != 1 || !strings.Contains(got[0]["value"].(string), "username=u,password=********,uid=1000,move") {
		t.Fatalf("findings: %v", got)
	}
	if r := owner.do("POST", "/api/stacks/home/deploy", nil); r.code() != "waits_for_owner" {
		t.Errorf("deploy: %d %s", r.Status, r.Raw)
	}
	mustAccept(t, owner, "home")
	save := func(what, compose, env, want string) {
		t.Helper()
		mustSaveStack(t, owner, compose, env)
		if got := policyOf(t, owner, "home"); got != want {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	save("another password", shareOf, "SMB=Yak22,,Tail2", "accepted")
	save("written in the file", strings.Replace(shareOf, "${SMB}", "Xenops3", 1), "", "accepted")
	save("a file that cannot be read", strings.Replace(shareOf, "${SMB}", "Xenops3${", 1), "", "refused")
	save("an option behind the password", shareOf, "SMB='Zebra1,,remount'", "waiting")
	mustAccept(t, owner, "home")
	save("another user", strings.Replace(shareOf, "username=u", "username=v", 1), "SMB='Zebra1,,remount'", "waiting")
	mustAccept(t, owner, "home")
	// The audit log quotes what the file holds by itself.
	mustSaveStack(t, owner, strings.Replace(shareOf, "${SMB}", "Xenops3", 1), "")
	mustAccept(t, owner, "home")
	if got := e.audited("stack.accept", "%[5]s"); !strings.Contains(got[0], "password=********") {
		t.Errorf("audit log: %q", got)
	}
	e.wantNowhere(owner, "Zebra1", "Yak22", "Tail2", "Xenops3")
}

// An acceptance is compared in the masked form, whatever form it is stored in.
func TestAStackAcceptedBeforeStaysAccepted(t *testing.T) {
	t.Parallel()
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	mustDo(t, owner, "POST", "/api/stacks", stackBody(shareOf, "SMB=Zebra1"))
	st, err := e.store.GetStack(t.Context(), "home")
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := e.srv.sealAcceptances("home", []stacks.Acceptance{{By: testUser, At: time.Now(), Setting: stacks.Setting{Setting: "volumes.films.driver_opts",
		Value: `{device: //nas/films, o: "username=u,password=Zebra1,uid=1000,move", type: cifs}`}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.AcceptStack(t.Context(), st, sealed); err != nil {
		t.Fatal(err)
	}
	if got := policyOf(t, owner, "home"); got != "accepted" {
		t.Errorf("after the upgrade: %s", got)
	}
	mustDo(t, owner, "POST", "/api/stacks/home/deploy", nil)
	mustSaveStack(t, owner, shareOf, "SMB=Yak22")
	if got := policyOf(t, owner, "home"); got != "accepted" {
		t.Errorf("with another password: %s", got)
	}
	mustDo(t, owner, "POST", "/api/stacks/home/deploy", nil)
	e.wantNowhere(owner, "Zebra1", "Yak22")
}

// mountError is Docker's when an SMB share does not answer. It masks "password="
// up to the first comma, and nothing else.
func mountError(data string) error {
	return errors.New("Error response from daemon: error while mounting volume '/var/lib/docker/volumes/blog_films/_data': failed to mount local volume: " +
		"mount //nas/films:/var/lib/docker/volumes/blog_films/_data, data: " + data + ": connection refused")
}

func TestAShareThatFailsDoesNotShowItsPassword(t *testing.T) {
	t.Parallel()
	compose := strings.Replace(shareOf, ",move", "", 1)
	for name, c := range map[string]struct {
		file, env string
		err       error
	}{
		"with a comma":     {compose, "SMB=Zebra1,,Tail2", mountError("addr=10.0.0.2,username=u,password=********,,Tail2,uid=1000")},
		"after a comma":    {compose, "SMB='Zebra1,Tail2'", mountError("username=u,password=********,Tail2,uid=1000")},
		"called pass":      {strings.Replace(compose, "password=", "pass=", 1), "SMB=Zebra1 Tail2", mountError("username=u,pass=Zebra1 Tail2,uid=1000")},
		"after a space":    {strings.Replace(compose, "password=", " password=", 1), "SMB=Zebra1", mountError("username=u, password=Zebra1,uid=1000")},
		"quoted by itself": {compose, `SMB=Zebra1"Tail2`, errors.New(`invalid value "Zebra1\"Tail2" (Zebra1"Tail2)`)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, admin := updateEnvOf(t, appCompose, 1, staysUp, staysUp)
			m := measuredFrom(e, admin)
			body := map[string]any{"name": "blog", "compose": c.file, "env": c.env}
			mustDo(t, admin, "PUT", "/api/stacks/blog", body)
			mustDo(t, admin, "POST", "/api/stacks/blog/deploy", nil)

			fails := func(method, path string) {
				t.Helper()
				if r := admin.do(method, path, nil); r.Status != 502 || !strings.Contains(string(r.Raw), "********") {
					t.Errorf("%s: %d %s", path, r.Status, r.Raw)
				}
			}
			e.engine.mu.Lock()
			e.engine.replaceErr[older], e.engine.replaceErr[newer] = c.err, c.err
			e.engine.mu.Unlock()
			fails("POST", "/api/stacks/blog/services/app/recreate")
			if got := updateApp(t, e, admin); !strings.Contains(got, "********") {
				t.Errorf("the update: %s", got)
			}

			// What Docker has can be older than the file.
			mustDo(t, admin, "PUT", "/api/stacks/blog", map[string]any{"name": "blog", "compose": c.file, "env": "SMB=changed"})
			e.docker.mu.Lock()
			e.docker.volumes = []docker.Volume{{Name: "blog_films", Driver: "local", Stack: "blog", Options: stacks.DeclaredOptions([]byte(c.file), []byte(c.env))[1]}}
			e.docker.actionErr = c.err
			e.docker.mu.Unlock()
			for _, path := range []string{"/api/stacks/blog/services/app/restart", "/api/stacks/blog/restart", "/api/containers/web/restart"} {
				fails("POST", path)
			}
			m.round(0)
			m.crashApp()
			m.during(3 * time.Minute)
			if len(m.openAlerts()) == 0 {
				t.Error("no Alert")
			}
			e.wantNowhere(admin, "Zebra1", "Tail2")
		})
	}
}
