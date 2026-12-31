//go:build integration

// Package integration exercises a running Marineris stack (see run.sh):
// first-run setup, certificates from a test ACME CA, routing, Authelia
// forward-auth, the stack security policy, the socket proxy allow-list and
// automatic rollback of a configuration Caddy rejects.
package integration

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/auth"
)

const (
	password = "Valles-Marineris-IT-2026!"
	zone     = "example.test"
)

var (
	localURL = env("IT_LOCAL_URL", "http://127.0.0.1:8081")
	edgeAddr = env("IT_EDGE_ADDR", "127.0.0.1:443")
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

type api struct {
	t      *testing.T
	cookie string
	csrf   string
}

func (a *api) do(method, path string, body any) (int, map[string]any, []byte) {
	a.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, localURL+path, rd)
	req.Header.Set("Origin", localURL)
	req.Header.Set("Content-Type", "application/json")
	if a.cookie != "" {
		req.Header.Set("Cookie", auth.SessionCookie+"="+a.cookie)
	}
	if a.csrf != "" {
		req.Header.Set("X-CSRF-Token", a.csrf)
	}
	res, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	for _, c := range res.Cookies() {
		if c.Name == auth.SessionCookie {
			a.cookie = c.Value
		}
	}
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if tok, ok := m["csrf_token"].(string); ok {
		a.csrf = tok
	}
	return res.StatusCode, m, raw
}

func (a *api) must(method, path string, body any) map[string]any {
	a.t.Helper()
	code, m, raw := a.do(method, path, body)
	if code != 200 {
		a.t.Fatalf("%s %s: HTTP %d: %s", method, path, code, raw)
	}
	return m
}

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %v: %v\n%s", args, err, out)
	}
	if args[0] == "stop" || args[0] == "kill" {
		waitUnlisted(t, args[1:])
	}
	return string(out)
}

// waitUnlisted waits until Docker's list, which Marineris reads, no longer has these
// containers among those that run. Docker answers a stop before it writes the new
// state to the disk, then to its list: 0.6 s later with Docker 28 and a busy disk.
func waitUnlisted(t *testing.T, names []string) {
	t.Helper()
	waitFor(t, fmt.Sprintf("the end of %v in Docker's list", names), 20*time.Second, func() error {
		for _, up := range strings.Fields(docker(t, "ps", "--format", "{{.Names}}")) {
			if slices.Contains(names, up) {
				return fmt.Errorf("%s is still listed as running", up)
			}
		}
		return nil
	})
}

// stackCompose runs docker compose on the stack, with the files it was started
// with (run.sh).
func stackCompose(t *testing.T, args ...string) {
	t.Helper()
	stackComposeWith(t, filepath.Join(os.Getenv("IT_COMPOSE_DIR"), "compose.yml"), args...)
}

// stackComposeWith does it with another file in place of compose.yml.
func stackComposeWith(t *testing.T, file string, args ...string) {
	t.Helper()
	dir := os.Getenv("IT_COMPOSE_DIR")
	docker(t, append([]string{"compose", "-p", "marineris", "--project-directory", dir, "--env-file", os.Getenv("IT_ENV_FILE"),
		"-f", file, "-f", filepath.Join(dir, "compose.it.yml")}, args...)...)
}

func waitFor(t *testing.T, what string, timeout time.Duration, fn func() error) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var err error
	for time.Now().Before(deadline) {
		if err = fn(); err == nil {
			return
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("timed out waiting for %s: %v", what, err)
}

// edgeClient talks to Caddy's published HTTPS port with any SNI.
func edgeClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, edgeAddr)
			},
			// The certificate comes from the throw-away Pebble CA; its
			// issuer is checked explicitly in TestStack.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // test against Pebble
		},
	}
}

func edgeGet(t *testing.T, url string, header map[string]string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := edgeClient().Do(req)
	if err != nil {
		return 0, err.Error(), nil
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

func poll(timeout time.Duration, fn func() error) error {
	deadline := time.Now().Add(timeout)
	var err error
	for time.Now().Before(deadline) {
		if err = fn(); err == nil {
			return nil
		}
		time.Sleep(2 * time.Second)
	}
	return err
}

// clientIPSeenByCaddy reads the client address of the latest request from
// Caddy's JSON access log.
func clientIPSeenByCaddy(t *testing.T) string {
	t.Helper()
	edgeGet(t, "https://web."+zone+"/", nil)
	var ip string
	waitFor(t, "access log entry", 30*time.Second, func() error {
		out, err := exec.Command("docker", "exec", "marineris-caddy", "tail", "-n", "1", "/var/log/caddy/access.log").CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		var entry struct {
			ClientIP string `json:"client_ip"`
			Request  struct {
				RemoteIP string `json:"remote_ip"`
			} `json:"request"`
		}
		if err := json.Unmarshal(bytes.TrimSpace(out), &entry); err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		ip = entry.ClientIP
		if ip == "" {
			ip = entry.Request.RemoteIP
		}
		if ip == "" {
			return fmt.Errorf("no client IP in %s", out)
		}
		return nil
	})
	return ip
}

func crowdsecDiagnostics(t *testing.T) {
	t.Helper()
	for _, args := range [][]string{
		{"exec", "marineris-crowdsec", "cscli", "decisions", "list"},
		{"exec", "marineris-crowdsec", "cscli", "bouncers", "list"},
		{"exec", "marineris-caddy", "tail", "-n", "3", "/var/log/caddy/access.log"},
	} {
		out, _ := exec.Command("docker", args...).CombinedOutput()
		t.Logf("docker %s:\n%s", strings.Join(args, " "), out)
	}
	out, _ := exec.Command("sh", "-c", "docker logs marineris-caddy 2>&1 | grep -i crowdsec | tail -n 30").CombinedOutput()
	t.Logf("caddy crowdsec logs:\n%s", out)
}

func servedIssuer(host string) (string, error) {
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", edgeAddr,
		&tls.Config{ServerName: host, InsecureSkipVerify: true}) //nolint:gosec // inspection only
	if err != nil {
		return "", err
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates[0].Issuer.CommonName, nil
}

// caddyAdminVolume returns the name Docker gives the volume of Caddy's
// administration socket.
func caddyAdminVolume(t *testing.T) string {
	t.Helper()
	name := strings.TrimSpace(docker(t, "inspect", "-f", `{{range .Mounts}}{{if eq .Destination "/run/caddy-admin"}}{{.Name}}{{end}}{{end}}`, "marineris-caddy"))
	if name == "" {
		t.Fatal("marineris-caddy has no volume on /run/caddy-admin")
	}
	return name
}

// TestStack prepares the stack once (first-run setup, certificates, the routes
// "web", "secure" and "ops"), then runs its parts in order.
func TestStack(t *testing.T) {
	a := &api{t: t}
	waitFor(t, "marineris", 2*time.Minute, func() error {
		code, _, _ := a.do("GET", "/api/health", nil)
		if code != 200 {
			return fmt.Errorf("health %d", code)
		}
		return nil
	})

	// --- First-run setup through the local listener --------------------
	logs := docker(t, "logs", "marineris")
	m := regexp.MustCompile(`"setup_token":"([A-Za-z0-9_-]+)"`).FindAllStringSubmatch(logs, -1)
	if len(m) == 0 {
		t.Fatal("setup token not found in the logs")
	}
	token := m[len(m)-1][1]
	begin := a.must("POST", "/api/setup/begin", map[string]string{"setup_token": token, "username": "admin"})
	secret := begin["totp_secret"].(string)
	code, _ := auth.TOTPCode(secret, auth.TOTPStep(time.Now()))
	a.must("POST", "/api/setup/finish", map[string]string{
		"setup_token": token, "username": "admin", "password": password,
		"totp_code": code, "acme_email": "it@example.test",
	})
	if c, _, _ := a.do("POST", "/api/setup/begin", map[string]string{"setup_token": token}); c != 409 {
		t.Fatalf("setup must not run twice, got %d", c)
	}

	crowdsec := withCrowdSec()
	if crowdsec {
		// The bouncer needs a running LAPI with the Caddy bouncer registered.
		waitFor(t, "crowdsec bouncer registration", 5*time.Minute, func() error {
			out, err := exec.Command("docker", "exec", "marineris-crowdsec", "cscli", "bouncers", "list", "-o", "raw").CombinedOutput()
			if err != nil {
				return fmt.Errorf("%w: %s", err, out)
			}
			if !strings.Contains(string(out), "caddy") {
				return fmt.Errorf("bouncer not registered: %s", out)
			}
			return nil
		})
	}

	// --- Point ACME at Pebble ------------------------------------------
	settings := a.must("GET", "/api/settings", nil)
	settings["acme_directory"] = "https://pebble:14000/dir"
	settings["acme_trusted_root_file"] = "/it-certs/root.pem"
	delete(settings, "setup_complete")
	a.must("PUT", "/api/settings", settings)
	if !crowdsec { // on by default
		a.must("POST", "/api/crowdsec/disable", nil)
	}

	// --- Domain (HTTP-01), demo stack and routes -------------------------
	a.must("POST", "/api/domains", map[string]any{"name": zone})

	// The policy refuses dangerous stacks before anything reaches Docker.
	for _, access := range []string{"volumes: ['/var/run/docker.sock:/var/run/docker.sock']", "use_api_socket: true"} {
		c, body, raw := a.do("POST", "/api/stacks/check", map[string]any{"name": "manager", "compose": "services:\n  x:\n    image: alpine:3\n    " + access + "\n"})
		if c != 200 || body["policy"] != "refused" || !strings.Contains(string(raw), "MARINERIS_ALLOWED_BIND_ROOTS=/srv,/mnt,/media,/var/run/docker.sock ") {
			t.Fatalf("access to Docker with %s: HTTP %d: %s", access, c, raw)
		}
	}
	a.must("POST", "/api/stacks", map[string]any{"name": "names", "compose": "services:\n  authelia:\n    image: alpine:3\n    command: [sleep, infinity]\n"})
	if c, _, raw := a.do("POST", "/api/stacks/names/deploy", nil); c == 200 || !strings.Contains(string(raw), "reserved for Marineris itself") {
		t.Fatalf("a service named authelia: HTTP %d: %s", c, raw)
	}
	if out := docker(t, "ps", "-aq", "--filter", "label=com.docker.compose.project=names"); strings.TrimSpace(out) != "" {
		t.Fatalf("containers of the refused stack: %s", out)
	}
	a.must("DELETE", "/api/stacks/names", nil)
	// Neither its volumes nor its data folder can be mounted; the volumes are
	// compared with those Docker lists.
	for setting, compose := range map[string]string{
		"volumes.v.name": "services:\n  x:\n    image: alpine:3\n    volumes: ['v:/v']\nvolumes:\n  v: {external: true, name: " + caddyAdminVolume(t) + "}\n",
		"volumes":        "services:\n  x:\n    image: alpine:3\n    volumes: ['../../secrets:/s:ro']\n",
	} {
		a.must("POST", "/api/stacks", map[string]any{"name": "mounts", "compose": compose})
		c, _, raw := a.do("POST", "/api/stacks/mounts/deploy", nil)
		if c == 200 || !strings.Contains(string(raw), `"setting":"`+setting+`"`) || !strings.Contains(string(raw), "Marineris itself") {
			t.Fatalf("a stack mounting what belongs to Marineris (%s): %d %s", setting, c, raw)
		}
		a.must("DELETE", "/api/stacks/mounts", nil)
	}

	compose := `services:
  web:
    image: caddy:2.11-alpine
    container_name: it-web
    command: ["caddy", "respond", "--listen", ":8000", "hello user=[{http.request.header.Remote-User}]"]
    networks: [default, apps]
networks:
  apps:
    external: true
    name: marineris-apps
`
	a.must("POST", "/api/stacks", map[string]any{"name": "it-demo", "compose": compose})
	a.must("POST", "/api/stacks/it-demo/deploy", nil)

	// An unsafe setting waits for the Owner, then the stack deploys.
	saved := a.must("POST", "/api/stacks", map[string]any{"name": "it-unsafe",
		"compose": "services:\n  app:\n    image: caddy:2.11-alpine\n    container_name: it-unsafe\n    command: [caddy, respond]\n    cap_add: [SYS_PTRACE]\n"})
	if c, body, _ := a.do("POST", "/api/stacks/it-unsafe/deploy", nil); saved["policy"] != "waiting" || c != 422 || body["code"] != "waits_for_owner" {
		t.Fatalf("unsafe stack: saved as %v, deployment answered %d %v", saved["policy"], c, body)
	}
	if c, _, _ := a.do("GET", "/api/containers/it-unsafe", nil); c != 404 {
		t.Fatalf("the unsafe stack has a container before it is accepted (HTTP %d)", c)
	}
	a.must("POST", "/api/stacks/it-unsafe/accept", map[string]any{"version": saved["version"],
		"settings": []map[string]string{{"service": "app", "setting": "cap_add", "value": "SYS_PTRACE"}}})
	a.must("POST", "/api/stacks/it-unsafe/deploy", nil)
	if d := a.must("GET", "/api/containers/it-unsafe", nil); d["state"] != "running" {
		t.Fatalf("the accepted stack is %v", d["state"])
	}
	a.must("DELETE", "/api/stacks/it-unsafe", nil)

	a.must("POST", "/api/routes", map[string]any{"name": "web", "host": "web." + zone, "kind": "container",
		"target": map[string]any{"container": "it-web", "port": 8000}, "auth": "none", "enabled": true})
	a.must("POST", "/api/routes", map[string]any{"name": "secure", "host": "secure." + zone, "kind": "container",
		"target": map[string]any{"container": "it-web", "port": 8000}, "auth": "authelia", "enabled": true})
	a.must("POST", "/api/routes", map[string]any{"name": "ops", "host": "ops." + zone, "kind": "container",
		"target": map[string]any{"container": "it-web", "port": 8000}, "auth": "restricted", "allow_list": map[string]any{"groups": []string{"admins"}}, "enabled": true})
	if cur := a.must("GET", "/api/config/components/authelia/current", nil); !strings.Contains(fmt.Sprint(cur["content"]), "group:admins") {
		t.Fatal("the admin-only route has no group rule in the Authelia configuration")
	}

	// --- Certificates are issued by the test CA -------------------------
	for _, host := range []string{"web." + zone, "secure." + zone, "ops." + zone, "auth." + zone} {
		waitFor(t, "certificate for "+host, 3*time.Minute, func() error {
			iss, err := servedIssuer(host)
			if err != nil {
				return err
			}
			if !strings.Contains(strings.ToLower(iss), "pebble") {
				return fmt.Errorf("issuer %q", iss)
			}
			return nil
		})
	}

	// --- Routing ----------------------------------------------------------
	status, out, _ := edgeGet(t, "https://web."+zone+"/", map[string]string{"remote-user": "admin", "Remote_User": "admin"})
	if status != 200 || !strings.Contains(out, "hello user=[]") {
		t.Fatalf("public route: %d %q", status, out)
	}
	// Protected route: anonymous requests are sent to the Authelia portal,
	// and a forged identity header changes nothing.
	// Authelia answers browsers with 302 and API clients with 401; both
	// point to the portal and never reach the application.
	for _, host := range []string{"secure." + zone, "ops." + zone} {
		for _, h := range []map[string]string{
			nil,
			{"Accept": "text/html"},
			{"Remote-User": "admin"},
			{"Remote-User": "admin", "Remote-Groups": "admins", "X-Forwarded-User": "admin"},
		} {
			status, out, hdr := edgeGet(t, "https://"+host+"/", h)
			if (status != 302 && status != 401) || !strings.HasPrefix(hdr.Get("Location"), "https://auth."+zone) || strings.Contains(out, "hello user") {
				t.Fatalf("protected route %s with %v: %d %q", host, h, status, out)
			}
			if h["Accept"] == "text/html" && status != 302 {
				t.Fatalf("browsers must be redirected, got %d", status)
			}
		}
	}
	waitFor(t, "authelia portal", time.Minute, func() error {
		status, _, _ := edgeGet(t, "https://auth."+zone+"/", nil)
		if status != 200 {
			return fmt.Errorf("portal status %d", status)
		}
		return nil
	})
	// --- The parts --------------------------------------------------------
	// Each needs only what is above, so that run.sh can run one alone. A part
	// that fails may leave the stack broken: the next ones do not run.
	// One line each, as the others: run.sh and the CI read their names here.
	known := strings.Fields(os.Getenv("IT_PARTS"))
	there := a.made()
	part := func(name string, fn func(t *testing.T)) {
		t.Helper()
		if len(known) > 0 && !contains(known, name) {
			t.Fatalf("run.sh does not find the part %q: declare it as the others", name)
		}
		if !t.Run(name, func(t *testing.T) {
			parent := a.t
			a.t = t
			defer func() { a.t = parent }()
			fn(t)
		}) {
			t.FailNow()
		}
		// What a part leaves gets in the way of another one, which may run in the
		// same job of the CI only after a new split.
		for thing := range a.made() {
			if !there[thing] {
				t.Errorf("the part %q leaves %s: remove it at its end", name, thing)
				there[thing] = true // told once
			}
		}
	}
	crowdsecPart := func(name string, fn func(t *testing.T)) {
		t.Helper()
		part(name, func(t *testing.T) {
			if !crowdsec {
				t.Skip("IT_CROWDSEC=0")
			}
			fn(t)
		})
	}

	// --- Overview and audit ---------------------------------------------
	// First: the changes of the other parts fill the only page of that log.
	part("overview-audit", func(t *testing.T) {
		ov := a.must("GET", "/api/overview", nil)
		if ov["docker_ok"] != true {
			t.Fatalf("docker not reachable through the proxy: %v", ov)
		}
		_, _, auditRaw := a.do("GET", "/api/audit", nil)
		for _, action := range []string{"setup.finish", "route.create", "stack.deploy", "settings.update"} {
			if !strings.Contains(string(auditRaw), action) {
				t.Errorf("audit log misses %s", action)
			}
		}
	})

	// --- Signing in survives Authelia's restarts (sessions in Valkey) ------
	part("sessions", func(t *testing.T) { sessionSurvivesRestarts(t, a, secret) })

	// Unknown hosts get nothing useful.
	part("unknown-host", func(t *testing.T) {
		if status, _, _ := edgeGet(t, "https://unknown."+zone+"/", nil); status == 200 {
			t.Fatal("unknown host served content")
		}
	})

	// --- Stack services: status, edit and recreate, restart, update -------
	part("stack-services", func(t *testing.T) {
		sv := a.must("GET", "/api/stacks/it-demo/services", nil)
		if sv["main"] != "web" || sv["state"] != "running" {
			t.Fatalf("stack services: %v", sv)
		}
		before := a.must("GET", "/api/containers/it-web", nil)
		a.must("PUT", "/api/stacks/it-demo/services/web", map[string]any{
			"environment": []map[string]string{{"key": "GREETING", "value": "hello"}},
			"labels":      []map[string]string{{"key": "io.marineris.main", "value": "true"}},
			"mounts":      []map[string]any{{"type": "volume", "source": "files", "target": "/srv/files", "read_only": true}},
			"deploy":      true,
		})
		after := a.must("GET", "/api/containers/it-web", nil)
		if after["id"] == before["id"] || !strings.Contains(fmt.Sprint(after["env"]), "GREETING=") {
			t.Fatalf("the edited service was not recreated with its new environment: %v", after["env"])
		}
		if !strings.Contains(fmt.Sprint(after["mounts"]), "it-demo_files:/srv/files") || fmt.Sprint(after["labels"].(map[string]any)["io.marineris.main"]) != "true" {
			t.Fatalf("the new volume or label is missing: %v %v", after["mounts"], after["labels"])
		}
		a.must("POST", "/api/stacks/it-demo/services/web/restart", nil)
		if u := updateService(t, a, "it-demo", "web"); u["outcome"] != "up_to_date" && u["outcome"] != "updated" {
			t.Fatalf("update: %v", u)
		}
		waitFor(t, "the recreated service behind its route", time.Minute, func() error {
			if status, _, _ := edgeGet(t, "https://web."+zone+"/", nil); status != 200 {
				return fmt.Errorf("status %d", status)
			}
			return nil
		})

		// --- Renaming a running stack keeps its data and its routes ----------
		a.must("POST", "/api/stacks/it-demo/rename", map[string]any{"name": "it-demo-renamed"})
		moved := a.must("GET", "/api/containers/it-web", nil)
		if moved["stack"] != "it-demo-renamed" || !strings.Contains(fmt.Sprint(moved["mounts"]), "it-demo_files:/srv/files") {
			t.Fatalf("renamed stack: stack %v, mounts %v (the volume must keep its name and data)", moved["stack"], moved["mounts"])
		}
		waitFor(t, "the renamed stack behind its route", time.Minute, func() error {
			if status, _, _ := edgeGet(t, "https://web."+zone+"/", nil); status != 200 {
				return fmt.Errorf("status %d", status)
			}
			return nil
		})
	})

	// --- What a service uses, before and after "Recreate" ------------------
	part("service-metrics", func(t *testing.T) { servicesAreMeasured(t, a) })

	// --- Marineris's own containers, and those made outside it -------------
	part("container-metrics", func(t *testing.T) { containersOutsideTheStacksAreMeasured(t, a) })

	// --- Logs as they are written, through Caddy and Authelia --------------
	part("live-logs", func(t *testing.T) { logsAreLive(t, a, secret) })
	part("live-logs-rights", func(t *testing.T) { logsOfCaddyAndAutheliaAreRefused(t, a, secret) })
	part("live-logs-limits", func(t *testing.T) { aHundredContainersAreFollowed(t, a) })
	part("live-logs-download", func(t *testing.T) { logsAreDownloaded(t, a, secret) })

	// --- An Update, and one whose Previous image comes back ----------------
	part("stack-update", func(t *testing.T) { imagesAreUpdatedAndReturned(t, a) })

	// --- Updates wait for the compose.yml of this version ------------------
	part("stack-update-whole", func(t *testing.T) { onlyWhatChangedIsUpdated(t, a) })
	part("stack-update-cut-short", func(t *testing.T) { anUpdateCutShortIsConcluded(t, a) })
	part("stack-update-cleaning", func(t *testing.T) { replacedImagesAreDeleted(t, a) })
	part("old-compose-file", func(t *testing.T) { anOlderComposeFileIsNoticed(t, a) })

	// --- Other disks, added in compose.override.yml ------------------------
	part("other-disks", func(t *testing.T) { otherDisksAreFollowed(t, a) })

	// --- Alerts of the services --------------------------------------------
	part("service-alerts", func(t *testing.T) { servicesThatStopAreAlerts(t, a) })
	part("service-troubles", func(t *testing.T) { servicesInTroubleAreAlerts(t, a) })

	// --- Volumes without a name keep their data ----------------------------
	part("unnamed-volumes", func(t *testing.T) { unnamedVolumesAreKept(t, a) })

	// --- Folders kept in memory --------------------------------------------
	part("memory-folders", func(t *testing.T) { foldersAreKeptInMemory(t, a) })

	// --- Disks mounted later in a folder, and one folder of a volume ----------
	part("later-disks", func(t *testing.T) { disksMountedLaterAreSeen(t, a) })
	part("sub-folder", func(t *testing.T) { aFolderOfAVolumeIsMounted(t, a) })

	// --- Network shares, on a server in a container ---------------------------
	part("nfs-share", func(t *testing.T) { nfsSharesAreUsed(t, a) })
	part("share-changes", func(t *testing.T) { changedSharesAreApplied(t, a) })
	part("smb-share", func(t *testing.T) { smbSharesAreUsed(t, a) })
	part("smb-share-changes", func(t *testing.T) { aPasswordChangedOnTheNASIsApplied(t, a) })
	part("share-deleted", func(t *testing.T) { deletedSharesKeepTheirFiles(t, a) })
	part("share-errors", func(t *testing.T) { sharesThatFailAreExplained(t, a) })

	// --- Routes lead to the containers of a renamed stack ------------------
	part("routes-follow-rename", func(t *testing.T) { routesFollowARename(t, a) })

	// --- Webhooks to apps behind routes, and none to the inside ------------
	part("webhooks", func(t *testing.T) { webhooksReachAppsBehindRoutes(t, a, secret) })

	// --- Alerts sent to ntfy, and the Heartbeat ----------------------------
	part("alerts-sent", func(t *testing.T) { alertsReachAPhone(t, a, secret) })

	// --- Alerts sent by e-mail ---------------------------------------------
	part("alerts-by-email", func(t *testing.T) { alertsReachAMailbox(t, a, secret) })

	// --- CrowdSec: Bans enforced at the edge, seen and lifted --------------
	crowdsecPart("crowdsec-command-line-bans", func(t *testing.T) {
		cur := a.must("GET", "/api/config/components/caddy/current", nil)
		if !strings.Contains(fmt.Sprint(cur["content"]), `"handler": "crowdsec"`) {
			t.Fatal("the CrowdSec handler is not in the Caddy configuration")
		}
		bansAreSeenAndLifted(t, a)
	})
	crowdsecPart("crowdsec-api-bans", func(t *testing.T) { banMadeByAnAdministrator(t, a) })
	crowdsecPart("crowdsec-trusted", func(t *testing.T) {
		freshStepUp(t, a, secret)
		trustedAddressesAreApplied(t, a)
	})
	crowdsecPart("crowdsec-stopped", func(t *testing.T) { crowdSecStopsAndComesBack(t, a) })
	crowdsecPart("crowdsec-sharing", func(t *testing.T) { sharingIsChosen(t, a, secret) })
	crowdsecPart("crowdsec-banned-page", func(t *testing.T) { bannedVisitorPage(t, a) })
	crowdsecPart("crowdsec-detections", func(t *testing.T) { scanIsDetected(t, a) })
	crowdsecPart("crowdsec-switch", func(t *testing.T) { crowdSecIsTurnedOffAndOn(t, a) })

	// --- A configuration Caddy rejects is rolled back --------------------
	part("rejected-configuration", func(t *testing.T) {
		settings := a.must("GET", "/api/settings", nil)
		delete(settings, "setup_complete")
		good := settings["acme_trusted_root_file"]
		settings["acme_trusted_root_file"] = "/it-certs/does-not-exist.pem"
		if c, body, raw := a.do("PUT", "/api/settings", settings); c != 502 || body["code"] != "apply_failed" {
			t.Fatalf("expected apply failure, got %d %s", c, raw)
		}
		if now := a.must("GET", "/api/settings", nil); now["acme_trusted_root_file"] != good {
			t.Fatal("settings not reverted after failed apply")
		}
		if status, out, _ := edgeGet(t, "https://web."+zone+"/", nil); status != 200 {
			t.Fatalf("traffic broken after rejected config: %d %q", status, out)
		}
	})

	// --- Server e-mail: Authelia restarts with it, and without it --------
	part("server-email", func(t *testing.T) {
		// (a 200 means Authelia is healthy again; nothing is sent)
		a.must("PUT", "/api/config/email", map[string]any{"host": "smtp." + zone, "port": 465, "security": "tls",
			"username": "server", "password": "it-smtp-password", "sender": "server@" + zone})
		if cur := a.must("GET", "/api/config/components/authelia/current", nil); !strings.Contains(fmt.Sprint(cur["content"]), "submissions://smtp."+zone) {
			t.Error("Authelia runs without the Server e-mail")
		}
		docker(t, "exec", "marineris-authelia", "test", "-s", "/secrets/smtp")
		a.must("DELETE", "/api/config/email", nil)
		docker(t, "exec", "marineris-authelia", "test", "!", "-s", "/secrets/smtp")
	})

	// --- Apps reach the portal again once Caddy's container is recreated --
	part("portal-from-apps", func(t *testing.T) { portalStaysReachable(t, a, secret) })

	// --- The Hub, opened to people who are not signed in -------------------
	part("visitors-hub", func(t *testing.T) { hubIsOpenedToVisitors(t, a, secret) })

	// --- A large Hub, reloaded --------------------------------------------
	crowdsecPart("large-hub", func(t *testing.T) { aLargeHubIsReloaded(t, a, secret) })

	// --- Docker starts again while the server of a share is off -------------
	// The last one: every container of the stack stops and starts.
	part("share-alerts", func(t *testing.T) { aShareThatIsOffIsAnAlert(t, a) })
}

// made gives the stacks, routes, webhooks and Network shares there are. The stack that
// "stack-services" renames for good goes by its first name.
func (a *api) made() map[string]bool {
	a.t.Helper()
	type named []struct{ Name string }
	var stacks, routes named
	var hooks struct{ Webhooks named }
	for path, into := range map[string]any{"/api/stacks": &stacks, "/api/routes": &routes, "/api/webhooks": &hooks} {
		status, _, raw := a.do("GET", path, nil)
		if status != http.StatusOK {
			a.t.Fatalf("GET %s: HTTP %d: %s", path, status, raw)
		}
		if err := json.Unmarshal(raw, into); err != nil {
			a.t.Fatalf("GET %s: %v", path, err)
		}
	}
	all := map[string]bool{}
	for kind, list := range map[string]named{"stack": stacks, "route": routes, "webhook": hooks.Webhooks} {
		for _, one := range list {
			name := one.Name
			if name == "it-demo-renamed" {
				name = "it-demo"
			}
			all[fmt.Sprintf("the %s %q", kind, name)] = true
		}
	}
	for _, thing := range sharesLeft(a.t) {
		all[thing] = true
	}
	return all
}

// nextCode waits until the authenticator shows another code.
func nextCode() {
	const step = 30 * time.Second
	time.Sleep(time.Until(time.Now().Truncate(step).Add(step)))
}

// freshStepUp proves the Owner's identity again.
func freshStepUp(t *testing.T, a *api, secret string) {
	t.Helper()
	waitFor(t, "a fresh step-up", 2*time.Minute, func() error {
		// A code is accepted once, so another one may be needed.
		code, _ := auth.TOTPCode(secret, auth.TOTPStep(time.Now()))
		if c, _, raw := a.do("POST", "/api/auth/reauth", map[string]string{"password": password, "code": code}); c != 200 {
			nextCode()
			return fmt.Errorf("HTTP %d: %s", c, raw)
		}
		return nil
	})
}

// signInAtPortal signs the Owner in to Authelia with their two factors, as c,
// which keeps cookies: signedIn then finds what target serves.
func signInAtPortal(t *testing.T, c *http.Client, secret, target string, signedIn func() error) {
	t.Helper()
	signInAtPortalAs(t, c, "admin", secret, target, signedIn)
}

// signInAtPortalAs does it for any User whose password is password.
func signInAtPortalAs(t *testing.T, c *http.Client, username, secret, target string, signedIn func() error) {
	t.Helper()
	post := func(path string, body map[string]any) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", "https://auth."+zone+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		raw, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("%s: %d %s", path, res.StatusCode, raw)
		}
	}
	waitFor(t, "the authenticator registered in Authelia", 2*time.Minute, func() error {
		// Authelia refuses a code it has seen: a new one each time.
		code, _ := auth.TOTPCode(secret, auth.TOTPStep(time.Now()))
		post("/api/firstfactor", map[string]any{"username": username, "password": password, "keepMeLoggedIn": false, "targetURL": target})
		b, _ := json.Marshal(map[string]any{"token": code, "targetURL": target})
		req, _ := http.NewRequest("POST", "https://auth."+zone+"/api/secondfactor/totp", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			nextCode()
			return fmt.Errorf("second factor: %d", res.StatusCode)
		}
		return signedIn()
	})
}

// sessionSurvivesRestarts signs in through the Authelia portal, then edits a
// route (which changes Authelia's configuration and restarts it) and
// restarts Valkey: the same session must still open the protected route.
func sessionSurvivesRestarts(t *testing.T, a *api, secret string) {
	t.Helper()
	c := edgeClient()
	c.Jar, _ = cookiejar.New(nil)
	target := "https://secure." + zone + "/"
	signedIn := func() error {
		res, err := c.Get(target)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 || !strings.Contains(string(b), "hello user=[admin]") {
			return fmt.Errorf("status %d %q", res.StatusCode, b)
		}
		return nil
	}
	signInAtPortal(t, c, secret, target, signedIn)

	startedAt := func() string {
		return strings.TrimSpace(docker(t, "inspect", "-f", "{{.State.StartedAt}}", "marineris-authelia"))
	}
	before := startedAt()
	route := a.must("POST", "/api/routes", map[string]any{"name": "secure2", "host": "secure2." + zone, "kind": "container",
		"target": map[string]any{"container": "it-web", "port": 8000}, "auth": "authelia", "enabled": true})["id"]
	defer a.must("DELETE", fmt.Sprintf("/api/routes/%.0f", route), nil)
	if startedAt() == before {
		t.Fatal("the route change did not restart Authelia; the test proves nothing")
	}
	waitFor(t, "the session after Authelia's restart", time.Minute, signedIn)

	docker(t, "restart", "marineris-valkey")
	waitFor(t, "the session after Valkey's restart", time.Minute, signedIn)
}

// caddyNames are the names of Caddy on the apps network.
func caddyNames(t *testing.T) []string {
	t.Helper()
	names, err := readCaddyNames()
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// readCaddyNames fails while Caddy is off the apps network: Docker cannot
// change the names of a container there, so Marineris takes it off the network
// and puts it back with the new ones.
func readCaddyNames() ([]string, error) {
	out, err := exec.Command("docker", "inspect", "-f", "{{json .NetworkSettings.Networks}}", "marineris-caddy").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("docker inspect marineris-caddy: %w\n%s", err, out)
	}
	var networks map[string]struct{ Aliases []string }
	if err := json.Unmarshal(out, &networks); err != nil {
		return nil, fmt.Errorf("%w: %s", err, out)
	}
	at, joined := networks["marineris-apps"]
	if !joined {
		return nil, fmt.Errorf("Caddy is not on the apps network")
	}
	return at.Aliases, nil
}

// portalStaysReachable creates an OIDC client and calls the portal from a
// container that is only on the apps network, before and after Caddy's
// container is recreated, as an upgrade does.
func portalStaysReachable(t *testing.T, a *api, secret string) {
	t.Helper()
	const app, portal = "it-oidc-app", "auth." + zone
	var domain any
	_, _, raw := a.do("GET", "/api/domains", nil)
	var domains []map[string]any
	if err := json.Unmarshal(raw, &domains); err != nil {
		t.Fatalf("domains: %v: %s", err, raw)
	}
	for _, d := range domains {
		if d["name"] == zone {
			domain = d["id"]
		}
	}
	freshStepUp(t, a, secret)
	if contains(caddyNames(t), portal) {
		t.Fatal("Caddy has the portal's name without an OIDC client")
	}
	client := a.must("POST", "/api/oidc-clients", map[string]any{"client_id": "it-app", "name": "Test app", "domain_id": domain, "auth": "authelia",
		"callback_addresses": []string{"https://web." + zone + "/callback"}})

	docker(t, "run", "-d", "--name", app, "--network", "marineris-apps", "--entrypoint", "sleep", "marineris-caddy:"+env("IT_TAG", "dev"), "infinity")
	defer func() { _ = exec.Command("docker", "rm", "-f", app).Run() }()
	fetch := func(url string) (string, error) {
		out, err := exec.Command("docker", "exec", app, "wget", "-q", "-O", "-", "-T", "5", "--no-check-certificate", url).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("%s: %w: %s", url, err, out)
		}
		return string(out), nil
	}
	reachesPortal := func() error {
		out, err := fetch("https://" + portal + "/.well-known/openid-configuration")
		if err == nil && !strings.Contains(out, `"issuer":"https://`+portal+`"`) {
			err = fmt.Errorf("not the portal: %s", out)
		}
		return err
	}
	// The address is one of the Internet; the route says why it fails, also
	// where the computer running the tests is offline.
	noWayOut := func(when string) {
		t.Helper()
		if routes := docker(t, "exec", app, "ip", "route"); strings.Contains(routes, "default") {
			t.Errorf("%s, the app has a way out: %s", when, routes)
		}
		if _, err := fetch("http://1.1.1.1/"); err == nil {
			t.Errorf("%s, the app reaches the Internet", when)
		}
	}
	waitFor(t, "the portal from the apps network", time.Minute, reachesPortal)
	noWayOut("before")
	names := caddyNames(t)

	id := func() string { return strings.TrimSpace(docker(t, "inspect", "-f", "{{.Id}}", "marineris-caddy")) }
	old := id()
	stackCompose(t, "up", "-d", "--no-deps", "--force-recreate", "caddy")
	if id() == old {
		t.Fatal("Caddy's container was not recreated; the test proves nothing")
	}
	// Housekeeping looks every minute; nobody does anything.
	waitFor(t, "Caddy's names after its container is recreated", 3*time.Minute, func() error {
		now, err := readCaddyNames()
		if err != nil {
			return err
		}
		if !contains(now, portal) {
			return fmt.Errorf("names: %v, before: %v", now, names)
		}
		return reachesPortal()
	})
	for _, n := range names {
		if !contains(caddyNames(t), n) {
			t.Errorf("Caddy lost the name %s", n)
		}
	}
	noWayOut("after")
	waitFor(t, "a route to a container", time.Minute, func() error {
		if status, _, _ := edgeGet(t, "https://web."+zone+"/", nil); status != 200 {
			return fmt.Errorf("status %d", status)
		}
		return nil
	})
	waitFor(t, "the end of the Alert on the apps network", time.Minute, func() error {
		if raw := fmt.Sprint(a.must("GET", "/api/overview", nil)["alerts"]); strings.Contains(raw, "apps network") {
			return fmt.Errorf("alerts: %s", raw)
		}
		return nil
	})
	a.must("DELETE", fmt.Sprintf("/api/oidc-clients/%v", client["id"]), nil)
}

// TestSocketProxyAllowList checks the Docker API restrictions from inside
// the Marineris network namespace (the only allowed client).
func TestSocketProxyAllowList(t *testing.T) {
	probe := func(netns, method, path, body string) string {
		args := []string{"run", "--rm", "--network", netns, "--entrypoint", "wget", "marineris-caddy:" + env("IT_TAG", "dev"),
			"-q", "-S", "-O", "/dev/null", "-T", "10"}
		if method == "POST" {
			args = append(args, "--header", "Content-Type: application/json", "--post-data", body)
		}
		args = append(args, "http://socket-proxy:2375"+path)
		out, _ := exec.Command("docker", args...).CombinedOutput()
		if m := regexp.MustCompile(`HTTP/1\.1 (\d+)`).FindStringSubmatch(string(out)); m != nil {
			return m[1]
		}
		return "error: " + strings.TrimSpace(string(out))
	}
	ns := "container:marineris"
	allowed := map[string]string{
		"/v1.44/_ping":                     "200",
		"/v1.44/containers/json":           "200",
		"/v1.44/containers/marineris/json": "200",
	}
	for path, want := range allowed {
		if got := probe(ns, "GET", path, ""); got != want {
			t.Errorf("GET %s: got %s, want %s", path, got, want)
		}
	}
	denied := []struct{ method, path, body string }{
		{"POST", "/v1.44/containers/marineris/exec", `{"Cmd":["id"]}`},
		{"POST", "/v1.44/build", "{}"},
		{"POST", "/v1.44/commit?container=marineris", "{}"},
		{"GET", "/v1.44/containers/marineris/archive?path=/", ""},
		{"GET", "/v1.44/containers/marineris/export", ""},
		{"POST", "/v1.44/containers/marineris/attach", "{}"},
		{"GET", "/v1.44/secrets", ""},
		{"GET", "/v1.44/swarm", ""},
		{"GET", "/v1.44/plugins", ""},
		{"POST", "/v1.44/containers/marineris/update", "{}"},
		// Bind mounts outside the allowed roots are refused by the proxy itself.
		{"POST", "/v1.44/containers/create", `{"Image":"alpine:3","HostConfig":{"Binds":["/:/host"]}}`},
		{"POST", "/v1.44/containers/create", `{"Image":"alpine:3","HostConfig":{"Binds":["/var/run/docker.sock:/s"]}}`},
	}
	for _, d := range denied {
		if got := probe(ns, d.method, d.path, d.body); got != "403" {
			t.Errorf("%s %s: got %s, want 403", d.method, d.path, got)
		}
	}
	// An image is tagged and deleted by its full ID only. The one asked for does
	// not exist: 404 is Docker's answer, so the request went through.
	del := func(path string) string {
		// nc ends its side with its input, and the proxy then gives the request up.
		out, _ := exec.Command("docker", "run", "--rm", "--network", ns, "--entrypoint", "sh", "marineris-caddy:"+env("IT_TAG", "dev"),
			"-c", `(printf 'DELETE %s HTTP/1.0\r\n\r\n' "$0"; sleep 2) | nc -w 10 socket-proxy 2375`, path).CombinedOutput()
		if m := regexp.MustCompile(`HTTP/1\.\d (\d+)`).FindStringSubmatch(string(out)); m != nil {
			return m[1]
		}
		return "error: " + strings.TrimSpace(string(out))
	}
	id := strings.Repeat("0", 64)
	for ref, want := range map[string]string{
		"sha256:" + id:             "404",
		"it-none:1":                "403",
		"it-none":                  "403",
		"it-none@sha256:" + id:     "403",
		id:                         "403",
		"sha256:" + id[:12]:        "403",
		"sha256:" + id + "/../x:1": "403",
	} {
		if got := probe(ns, "POST", "/v1.44/images/"+ref+"/tag?repo=it-none&tag=2", ""); got != want {
			t.Errorf("tagging %s: got %s, want %s", ref, got, want)
		}
		if got := del("/v1.44/images/" + ref); got != want {
			t.Errorf("deleting %s: got %s, want %s", ref, got, want)
		}
	}
	// Any other container on the docker-api network is refused entirely.
	if got := probe("marineris_docker-api", "GET", "/v1.44/_ping", ""); got != "403" {
		t.Errorf("foreign client on docker-api network: got %s, want 403", got)
	}
}

// TestHardening checks the runtime security settings of the stack.
func TestHardening(t *testing.T) {
	for _, name := range []string{"marineris", "marineris-caddy", "marineris-authelia", "marineris-valkey", "marineris-socket-proxy"} {
		var info []struct {
			Config struct {
				User string
			}
			HostConfig struct {
				Privileged     bool
				ReadonlyRootfs bool
				CapDrop        []string
				CapAdd         []string
				SecurityOpt    []string
				PortBindings   map[string][]struct{ HostIp, HostPort string }
			}
		}
		if err := json.Unmarshal([]byte(docker(t, "inspect", name)), &info); err != nil || len(info) != 1 {
			t.Fatalf("inspect %s: %v", name, err)
		}
		hc := info[0].HostConfig
		if hc.Privileged || !hc.ReadonlyRootfs || len(hc.CapAdd) != 0 || !contains(hc.CapDrop, "ALL") || !contains(hc.SecurityOpt, "no-new-privileges:true") {
			t.Errorf("%s is not hardened: %+v", name, hc)
		}
		if u := info[0].Config.User; u == "" || strings.HasPrefix(u, "0") || u == "root" {
			t.Errorf("%s runs as root (%q)", name, u)
		}
		if name == "marineris" {
			for port, binds := range hc.PortBindings {
				for _, b := range binds {
					if b.HostIp != "127.0.0.1" {
						t.Errorf("marineris publishes %s on %q: must be loopback only", port, b.HostIp)
					}
				}
			}
		}
	}
	mounts := docker(t, "inspect", "--format", "{{range .Mounts}}{{.Source}} {{end}}", "marineris")
	if strings.Contains(mounts, "docker.sock") {
		t.Fatal("the Docker socket must never be mounted into Marineris")
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
