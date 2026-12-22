package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/store"
)

const (
	serverEmailPath = "/api/config/email"
	smtpPasswordVar = "AUTHELIA_NOTIFIER_SMTP_PASSWORD_FILE"
	filesystemOnly  = "map[disable_startup_check:true filesystem:map[filename:/notifications/notification.txt]]"
)

// serverEmail returns a valid payload with changes.
func serverEmail(changes map[string]any) map[string]any {
	b := map[string]any{"host": smtpHost, "port": 465, "security": "tls", "username": smtpUser,
		"password": smtpPassword, "sender": "Marineris <server@example.com>"}
	for k, v := range changes {
		b[k] = v
	}
	return b
}

// emailEnv is usersEnv with Authelia's configuration applied once.
func emailEnv(t *testing.T) (*env, *client) {
	t.Helper()
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	if r := owner.do("POST", "/api/config/apply", nil); r.Status != 200 {
		t.Fatalf("first apply: %d %s", r.Status, r.Raw)
	}
	return e, owner
}

func (e *env) saveEmail(c *client, changes map[string]any) {
	e.t.Helper()
	if r := c.do("PUT", serverEmailPath, serverEmail(changes)); r.Status != 200 {
		e.t.Fatalf("save: %d %s", r.Status, r.Raw)
	}
}

// notifier reads back Authelia's notifier from the written configuration.
func (e *env) notifier() string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.srv.Config.AutheliaDir(), "configuration.yml"))
	if err != nil {
		e.t.Fatal(err)
	}
	var doc struct {
		Notifier map[string]any `yaml:"notifier"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		e.t.Fatal(err)
	}
	return fmt.Sprint(doc.Notifier)
}

// smtpSecret reads the password file given to Authelia.
func (e *env) smtpSecret() string {
	e.t.Helper()
	p := filepath.Join(e.srv.Config.AutheliaSecrets(), "smtp")
	fi, err := os.Stat(p)
	if err != nil {
		e.t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		e.t.Errorf("password file mode: %o", fi.Mode().Perm())
	}
	b, err := os.ReadFile(p)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func (e *env) restarts() int {
	e.docker.mu.Lock()
	defer e.docker.mu.Unlock()
	return len(e.docker.actions)
}

func (e *env) emailAudit() string {
	e.t.Helper()
	entries, err := e.store.ListAudit(context.Background(), 100)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, a := range entries {
		if strings.HasPrefix(a.Action, "email.") {
			out = append([]string{fmt.Sprintf("%s %s %v %s", a.Actor, a.Action, a.Success, a.Details)}, out...)
		}
	}
	return strings.Join(out, "\n")
}

func TestServerEmailReachesAuthelia(t *testing.T) {
	e, owner := emailEnv(t)
	if r := owner.do("GET", serverEmailPath, nil); r.Status != 200 || r.Body["email"] != nil {
		t.Fatalf("without one: %d %s", r.Status, r.Raw)
	}
	if got := e.notifier(); got != filesystemOnly {
		t.Fatalf("without a Server e-mail: %s", got)
	}

	e.saveEmail(owner, nil)
	want := `map[disable_startup_check:true smtp:map[address:submissions://smtp.example.com:465 sender:"Marineris" <server@example.com> tls:map[minimum_version:TLS1.2] username:server@example.com]]`
	if got := e.notifier(); got != want {
		t.Errorf("implicit TLS:\n got  %s\n want %s", got, want)
	}
	if got := e.smtpSecret(); got != smtpPassword {
		t.Errorf("password file: %q", got)
	}
	if env := strings.Join(e.docker.lastRun.Env, "\n"); !strings.Contains(env, smtpPasswordVar+"=/secrets/smtp") {
		t.Errorf("validate-config runs without the password file: %s", env)
	}

	// Another field, without typing the password again.
	e.saveEmail(owner, map[string]any{"security": "starttls", "sender": "server@example.com", "password": ""})
	if got := e.notifier(); !strings.Contains(got, "address:smtp://smtp.example.com:465 ") || strings.Contains(got, "disable_starttls") || strings.Contains(got, "disable_require_tls") {
		t.Errorf("STARTTLS: %s", got)
	}
	if got := e.smtpSecret(); got != smtpPassword {
		t.Errorf("password file after an update without it: %q", got)
	}

	// A new password alone: Authelia reads the file only when it starts.
	before := e.restarts()
	e.saveEmail(owner, map[string]any{"security": "starttls", "sender": "server@example.com", "password": "another-One"})
	if got := e.smtpSecret(); got != "another-One" || e.restarts() != before+1 {
		t.Errorf("new password: file %q, %d restarts", got, e.restarts()-before)
	}

	if r := owner.do("DELETE", serverEmailPath, nil); r.Status != 200 {
		t.Fatalf("remove: %d %s", r.Status, r.Raw)
	}
	if got, file := e.notifier(), e.smtpSecret(); got != filesystemOnly || file != "" {
		t.Errorf("after removal: %s, file %q", got, file)
	}
	// Authelia refuses the variable next to the filesystem notifier.
	if env := strings.Join(e.docker.lastRun.Env, "\n"); strings.Contains(env, smtpPasswordVar) {
		t.Errorf("validate-config still gets the password file: %s", env)
	}
	if r := owner.do("GET", serverEmailPath, nil); r.Body["email"] != nil {
		t.Errorf("read after removal: %s", r.Raw)
	}
}

func TestServerEmailFieldsAreChecked(t *testing.T) {
	e, owner := emailEnv(t)
	for _, c := range []struct {
		field string
		value any
	}{
		{"host", ""}, {"host", "smtp"}, {"host", "10.0.0.1"}, {"host", "smtp.example.com/x"},
		{"port", 0}, {"port", 65536},
		{"security", ""}, {"security", "none"}, {"security", "plain"},
		{"username", ""}, {"username", "a\nb"}, {"username", "{{ env }}"},
		{"password", ""}, {"password", "a\nb"},
		{"sender", ""}, {"sender", "nobody"}, {"sender", "a@example.com\r\nBcc: b@example.com"}, {"sender", "{a} <a@example.com>"},
	} {
		body := serverEmail(map[string]any{c.field: c.value})
		for _, call := range [][2]string{{"PUT", serverEmailPath}, {"POST", serverEmailPath + "/test"}} {
			if r := owner.do(call[0], call[1], body); r.Status != 400 || r.field() != c.field {
				t.Errorf("%s %s %q: %d %s", call[0], c.field, c.value, r.Status, r.Raw)
			}
		}
	}
	if got := e.notifier(); got != filesystemOnly {
		t.Errorf("a refused save reached Authelia: %s", got)
	}
}

// The saved password never goes to a server it was not typed for.
func TestTheSavedPasswordStaysWithItsServer(t *testing.T) {
	e, owner := emailEnv(t)
	srv := newSMTPServer(t, func(s *smtpServer) { s.implicit = true })
	e.useSMTP(srv)
	e.saveEmail(owner, nil)
	for what, changes := range map[string]map[string]any{
		"host": {"host": "evil.example.com", "password": ""},
		"port": {"port": 2465, "password": ""},
	} {
		for _, call := range [][2]string{{"PUT", serverEmailPath}, {"POST", serverEmailPath + "/test"}} {
			r := owner.do(call[0], call[1], serverEmail(changes))
			if r.Status != 400 || r.field() != "password" || !strings.Contains(string(r.Raw), "enter the password again: the "+what+" changed") {
				t.Errorf("%s with another %s: %d %s", call[0], what, r.Status, r.Raw)
			}
		}
	}
	if got := srv.received(); len(got) != 0 {
		t.Errorf("sent: %q", got)
	}
	if got := e.notifier(); !strings.Contains(got, "smtp.example.com:465") {
		t.Errorf("notifier: %s", got)
	}
	// The same host in other letters is the same host.
	same := serverEmail(map[string]any{"host": "SMTP.Example.com", "password": ""})
	if r := owner.do("PUT", serverEmailPath, same); r.Status != 200 {
		t.Errorf("same host, save: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("POST", serverEmailPath+"/test", same); r.Status != 200 || r.Body["ok"] != true {
		t.Errorf("same host, test: %d %s", r.Status, r.Raw)
	}
	// With the password typed again, the host changes.
	e.saveEmail(owner, map[string]any{"host": "mail.example.com", "password": "typed-Again"})
	if got := e.smtpSecret(); got != "typed-Again" {
		t.Errorf("password file: %q", got)
	}
}

func TestWhoMayChangeTheServerEmail(t *testing.T) {
	e, owner := emailEnv(t)
	e.useSMTP(newSMTPServer(t, func(s *smtpServer) { s.implicit = true }))
	e.addUser("dave", store.GroupAdmins, store.GroupProxyAdmins)
	calls := [][2]string{{"PUT", serverEmailPath}, {"POST", serverEmailPath + "/test"}, {"DELETE", serverEmailPath}}
	do := func(c *client, call [2]string) resp {
		if call[0] == "DELETE" {
			return c.do(call[0], call[1], nil)
		}
		return c.do(call[0], call[1], serverEmail(nil))
	}
	dave, bob, carol := e.signedIn("dave"), e.signedIn("bob"), e.signedIn("carol")
	for name, c := range map[string]*client{"Owner": owner, "Proxy & SSO Administrator": dave} {
		for _, call := range calls {
			if r := do(c, call); r.Status != 200 {
				t.Errorf("%s %s: %d %s", name, call, r.Status, r.Raw)
			}
		}
	}
	e.saveEmail(owner, nil)
	fresh := e.autheliaClient(testUser)
	fresh.do("GET", "/api/auth/session", nil)
	for _, call := range calls {
		if r := do(bob, call); !refused(r) {
			t.Errorf("Administrator %s: %d %s", call, r.Status, r.Raw)
		}
		if r := do(carol, call); !refused(r) {
			t.Errorf("User %s: %d %s", call, r.Status, r.Raw)
		}
		if r := do(fresh, call); r.code() != "reauth_required" {
			t.Errorf("without step-up %s: %d %s", call, r.Status, r.Raw)
		}
	}
	r := bob.do("GET", serverEmailPath, nil)
	want := map[string]any{"host": smtpHost, "port": 465.0, "security": "tls", "username": smtpUser,
		"sender": `"Marineris" <server@example.com>`, "password_set": true}
	if r.Status != 200 || fmt.Sprint(r.Body["email"]) != fmt.Sprint(want) {
		t.Errorf("Administrator reads: %d %s", r.Status, r.Raw)
	}
	if r := carol.do("GET", serverEmailPath, nil); !refused(r) {
		t.Errorf("User reads: %d %s", r.Status, r.Raw)
	}
}

func TestTheSMTPPasswordIsNeverShown(t *testing.T) {
	e, owner := emailEnv(t)
	e.saveEmail(owner, nil)
	st, err := e.store.GetSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sealed := st.Email.Password
	if sealed == "" || strings.Contains(sealed, smtpPassword) {
		t.Fatalf("stored password: %q", sealed)
	}
	paths := []string{serverEmailPath, "/api/settings", "/api/config/summary", "/api/audit",
		"/api/config/components/authelia/current", "/api/config/components/authelia/history"}
	for _, v := range owner.do("GET", "/api/config/components/authelia/history", nil).array() {
		paths = append(paths, fmt.Sprintf("/api/config/versions/%v", v["id"]))
	}
	if len(paths) < 8 {
		t.Fatalf("history versions missing: %v", paths)
	}
	for _, p := range paths {
		r := owner.do("GET", p, nil)
		if r.Status != 200 || strings.Contains(string(r.Raw), smtpPassword) || strings.Contains(string(r.Raw), sealed) {
			t.Errorf("%s: %d %s", p, r.Status, r.Raw)
		}
	}
}

// The general settings, open to every Administrator, neither show nor touch
// the Server e-mail.
func TestGeneralSettingsLeaveTheServerEmailAlone(t *testing.T) {
	e, owner := emailEnv(t)
	if r := owner.do("POST", "/api/domains", map[string]any{"name": "example.com"}); r.Status != 200 {
		t.Fatalf("domain: %d %s", r.Status, r.Raw)
	}
	e.saveEmail(owner, nil)
	bob := e.signedIn("bob")
	st := bob.do("GET", "/api/settings", nil).Body
	if _, there := st["email"]; there {
		t.Errorf("shown: %v", st["email"])
	}
	delete(st, "setup_complete")
	st["hub_title"] = "Home"
	if r := bob.do("PUT", "/api/settings", st); r.Status != 200 || r.Body["email"] != nil {
		t.Fatalf("general settings: %d %s", r.Status, r.Raw)
	}
	e.srv.Wait()
	if got := e.notifier(); !strings.Contains(got, "submissions://") {
		t.Errorf("notifier after a general save: %s", got)
	}
	st["email"] = nil
	if r := bob.do("PUT", "/api/settings", st); r.Status != 400 {
		t.Errorf("email through the general settings: %d %s", r.Status, r.Raw)
	}
}

func TestAServerEmailThatDoesNotApplyIsNotKept(t *testing.T) {
	for name, tc := range map[string]struct {
		breakIt func(e *env)
		status  int
	}{
		"refused by validate-config": {func(e *env) { e.docker.invalid = "x  - notifier: smtp: odd" }, 400},
		"Authelia does not start": {func(e *env) {
			e.configs.AutheliaHealth = func(context.Context) error {
				if e.smtpSecret() != smtpPassword {
					return errors.New("not answering")
				}
				return nil
			}
		}, 502},
	} {
		t.Run(name, func(t *testing.T) {
			e, owner := emailEnv(t)
			e.saveEmail(owner, nil)
			before := e.notifier()
			tc.breakIt(e)
			r := owner.do("PUT", serverEmailPath, serverEmail(map[string]any{"host": "mail.example.com", "password": "another-One"}))
			if r.Status != tc.status {
				t.Fatalf("save: %d %s", r.Status, r.Raw)
			}
			if got := e.notifier(); got != before {
				t.Errorf("notifier: %s", got)
			}
			if got := e.smtpSecret(); got != smtpPassword {
				t.Errorf("password file: %q", got)
			}
			if em, _ := owner.do("GET", serverEmailPath, nil).Body["email"].(map[string]any); em["host"] != smtpHost {
				t.Errorf("stored: %v", em)
			}
		})
	}
}

func TestARestoreKeepsTheServerEmail(t *testing.T) {
	e, owner := emailEnv(t)
	old := e.lastVersion("authelia")
	e.saveEmail(owner, nil)
	mustRestore(t, owner, old)
	if got, file := e.notifier(), e.smtpSecret(); !strings.Contains(got, "submissions://") || file != smtpPassword {
		t.Errorf("after the restore: %s, file %q", got, file)
	}
}

// Authelia refuses to start with the filesystem notifier and a password.
func TestRestoringAVersionWithoutInputsEmptiesThePasswordFile(t *testing.T) {
	e, owner := emailEnv(t)
	bundle, err := json.Marshal(map[string][]byte{"config": []byte(e.autheliaFile()), "users": []byte("users: {}\n")})
	if err != nil {
		t.Fatal(err)
	}
	old := e.oldVersion("authelia", string(bundle), nil, "")
	e.saveEmail(owner, nil)
	mustRestore(t, owner, old)
	if got, file := e.notifier(), e.smtpSecret(); got != filesystemOnly || file != "" {
		t.Errorf("after the restore: %s, file %q", got, file)
	}
	// The next change brings the Server e-mail back, password included.
	if r := owner.do("POST", "/api/config/apply", nil); r.Status != 200 {
		t.Fatalf("apply: %d %s", r.Status, r.Raw)
	}
	if got, file := e.notifier(), e.smtpSecret(); !strings.Contains(got, "submissions://") || file != smtpPassword {
		t.Errorf("after the next apply: %s, file %q", got, file)
	}
}

func TestATestEmailIsDelivered(t *testing.T) {
	for name, tc := range map[string]struct {
		setUp    func(*smtpServer)
		security string
	}{
		"implicit TLS":         {func(s *smtpServer) { s.implicit = true }, "tls"},
		"STARTTLS":             {func(*smtpServer) {}, "starttls"},
		"STARTTLS, only LOGIN": {func(s *smtpServer) { s.mechanisms = "LOGIN" }, "starttls"},
	} {
		t.Run(name, func(t *testing.T) {
			e, owner := emailEnv(t)
			srv := newSMTPServer(t, tc.setUp)
			e.useSMTP(srv)
			// Submitted, not saved: to the server's address, the Owner having
			// none of their own.
			r := owner.do("POST", serverEmailPath+"/test", serverEmail(map[string]any{"security": tc.security}))
			if r.Status != 200 || r.Body["ok"] != true || r.Body["to"] != "ops@example.com" {
				t.Fatalf("submitted: %d %s", r.Status, r.Raw)
			}
			if r := owner.do("GET", serverEmailPath, nil); r.Body["email"] != nil {
				t.Errorf("a test stored the account: %s", r.Raw)
			}
			// Saved, and to the User's own address.
			e.saveEmail(owner, map[string]any{"security": tc.security})
			if r := owner.do("PUT", fmt.Sprintf("/api/users/%d", e.userID(testUser)), map[string]any{"display_name": "Admin", "email": "me@example.com"}); r.Status != 200 {
				t.Fatalf("own address: %d %s", r.Status, r.Raw)
			}
			if r := owner.do("POST", serverEmailPath+"/test", nil); r.Status != 200 || r.Body["ok"] != true || r.Body["to"] != "me@example.com" {
				t.Fatalf("saved: %d %s", r.Status, r.Raw)
			}
			got := srv.received()
			if len(got) != 2 || !strings.HasPrefix(got[0], "ops@example.com\n") || !strings.HasPrefix(got[1], "me@example.com\n") {
				t.Fatalf("received: %q", got)
			}
			for _, h := range []string{"From: \"Marineris\" <server@example.com>\n", "To: <me@example.com>\n", "Subject: ", "Date: ", "Message-ID: <"} {
				if !strings.Contains(got[1], h) {
					t.Errorf("message lacks %q:\n%s", h, got[1])
				}
			}
			if strings.Contains(srv.beforeTLS(), "AUTH ") {
				t.Errorf("signed in before TLS: %s", srv.beforeTLS())
			}
		})
	}
	e, owner := emailEnv(t)
	e.useSMTP(newSMTPServer(t, func(*smtpServer) {}))
	if r := owner.do("POST", serverEmailPath+"/test", nil); r.Status != 404 {
		t.Errorf("nothing saved, nothing submitted: %d %s", r.Status, r.Raw)
	}
}

func TestAFailedTestEmailSaysWhy(t *testing.T) {
	const wrong = `wrong-"Pa55\wörd`
	for name, tc := range map[string]struct {
		setUp     func(*smtpServer)
		untrusted bool
		security  string
		want      string
	}{
		"refused login":             {setUp: func(s *smtpServer) { s.implicit = true }, security: "tls", want: "535 5.7.8 bad credentials: •••• ••••"},
		"no common sign-in method":  {setUp: func(s *smtpServer) { s.mechanisms = "XOAUTH2" }, security: "starttls", want: "XOAUTH2"},
		"STARTTLS not offered":      {setUp: func(s *smtpServer) { s.noStartTLS = true }, security: "starttls", want: "does not offer STARTTLS"},
		"certificate not trusted":   {setUp: func(*smtpServer) {}, untrusted: true, security: "starttls", want: "certificate"},
		"server that never answers": {setUp: func(s *smtpServer) { s.silent = true }, security: "starttls", want: "timeout"},
	} {
		t.Run(name, func(t *testing.T) {
			e, owner := emailEnv(t)
			srv := newSMTPServer(t, tc.setUp)
			e.useSMTP(srv)
			if tc.untrusted {
				e.srv.Email.Roots = nil
			}
			r := owner.do("POST", serverEmailPath+"/test", serverEmail(map[string]any{"security": tc.security, "password": wrong}))
			if r.Status != 200 || r.Body["ok"] != false || !strings.Contains(fmt.Sprint(r.Body["error"]), tc.want) {
				t.Fatalf("answer: %d %s", r.Status, r.Raw)
			}
			seen := fmt.Sprint(r.Body) + e.emailAudit() + srv.beforeTLS()
			if strings.Contains(seen, wrong) || strings.Contains(seen, base64.StdEncoding.EncodeToString([]byte(wrong))) {
				t.Errorf("password leaked: %s", seen)
			}
			if len(srv.received()) != 0 {
				t.Error("delivered")
			}
			if !strings.Contains(e.emailAudit(), "admin email.test false ") {
				t.Errorf("audit: %s", e.emailAudit())
			}
		})
	}
}

func TestServerEmailChangesAreAudited(t *testing.T) {
	e, owner := emailEnv(t)
	e.useSMTP(newSMTPServer(t, func(s *smtpServer) { s.implicit = true }))
	e.saveEmail(owner, nil)
	e.saveEmail(owner, nil) // changes nothing
	e.saveEmail(owner, map[string]any{"security": "starttls", "password": ""})
	e.saveEmail(owner, map[string]any{"security": "starttls", "password": "another-One"})
	e.saveEmail(owner, map[string]any{"security": "tls"})
	owner.do("POST", serverEmailPath+"/test", nil)
	owner.do("DELETE", serverEmailPath, nil)
	if r := owner.do("DELETE", serverEmailPath, nil); r.Status != 404 {
		t.Errorf("removing twice: %d %s", r.Status, r.Raw)
	}
	want := strings.Join([]string{
		`admin email.settings true host: none → smtp.example.com; port: none → 465; security: none → tls; username: none → server@example.com; sender: none → "Marineris" <server@example.com>; password changed`,
		"admin email.settings true security: tls → starttls",
		"admin email.settings true password changed",
		"admin email.settings true security: starttls → tls; password changed",
		"admin email.test true ",
		"admin email.remove true ",
	}, "\n")
	if got := e.emailAudit(); got != want {
		t.Errorf("audit:\n%s\nwant:\n%s", got, want)
	}
}

// useSMTP sends the server's test e-mails to srv.
func (e *env) useSMTP(srv *smtpServer) {
	e.srv.Email.Roots, e.srv.Email.Dial, e.srv.Email.Timeout = srv.roots, srv.dial, time.Second
}
