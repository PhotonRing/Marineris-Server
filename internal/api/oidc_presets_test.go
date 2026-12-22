package api

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
)

const presetsPath = "/api/oidc-presets"

func strs(v any) []string {
	out := []string{}
	for _, s := range v.([]any) {
		out = append(out, s.(string))
	}
	return out
}

// presetClient is what the web interface sends for a preset and the address of
// its app, without the options.
func presetClient(domain int64, p map[string]any, app string, changes map[string]any) map[string]any {
	var callbacks []string
	for _, a := range strs(p["callback_addresses"]) {
		callbacks = append(callbacks, strings.ReplaceAll(a, "{app}", app))
	}
	b := map[string]any{"client_id": p["id"], "name": p["name"], "domain_id": domain, "auth": "authelia", "preset": p["id"], "callback_addresses": callbacks}
	for k, v := range changes {
		b[k] = v
	}
	return b
}

func presetNamed(t *testing.T, c *client, id string) map[string]any {
	t.Helper()
	for _, p := range c.do("GET", presetsPath, nil).array() {
		if p["id"] == id {
			return p
		}
	}
	t.Fatalf("no preset %s", id)
	return nil
}

func TestAnOIDCClientIsCreatedFromEachPreset(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcEnv(t)
	options := []string{"pkce", "id_token_claims", "refresh_tokens", "secret_method"}
	placeholder := regexp.MustCompile(`\{[a-z_]*\}`)
	var ids []string
	for _, p := range owner.do("GET", presetsPath, nil).array() {
		id := p["id"].(string)
		ids = append(ids, id)
		path, secret := mustCreateClient(t, owner, presetClient(domain, p, "https://"+id+".example.com", nil))
		r := owner.do("GET", path, nil)
		if r.Body["preset"] != id || secret == "" {
			t.Errorf("%s: %s", id, r.Raw)
		}
		// The options left out are those of the preset.
		for _, o := range options {
			if p[o] == nil || r.Body[o] != p[o] {
				t.Errorf("%s: %s is %v, the preset has %v", id, o, r.Body[o], p[o])
			}
		}
		if got := e.audited("oidc_client.create", "%[5]s")[0]; !strings.Contains(got, "; preset "+id+"; ") {
			t.Errorf("audit: %s", got)
		}
		// The instructions give the app everything it needs, with values that
		// the web interface knows how to fill in.
		all := ""
		for _, step := range p["steps"].([]any) {
			step := step.(map[string]any)
			if step["title"] == "" {
				t.Errorf("%s: a step without a title", id)
			}
			fields, _ := step["fields"].([]any)
			for _, f := range fields {
				f := f.(map[string]any)
				if f["label"] == "" || f["value"] == "" {
					t.Errorf("%s: a field without a label or a value: %v", id, f)
				}
				all += f["value"].(string) + "\n"
			}
		}
		for _, needed := range []string{"{issuer}", "{client_id}", "{secret}"} {
			if !strings.Contains(all, needed) {
				t.Errorf("%s: the instructions do not give %s", id, needed)
			}
		}
		for _, used := range placeholder.FindAllString(all, -1) {
			if !slices.Contains([]string{"{app}", "{issuer}", "{client_id}", "{secret}"}, used) {
				t.Errorf("%s: unknown placeholder %s", id, used)
			}
		}
	}
	if want := "nextcloud immich jellyfin paperless grafana forgejo gitea vaultwarden home-assistant"; strings.Join(ids, " ") != want {
		t.Errorf("presets: %v, want %s", ids, want)
	}
}

func TestThePresetOfAnOIDCClientIsChosenOnce(t *testing.T) {
	t.Parallel()
	_, owner, domain := oidcEnv(t)
	immich := presetNamed(t, owner, "immich")
	for why, changes := range map[string]map[string]any{
		"no such preset":               {"preset": "photoprism"},
		"keeps a secret, so it cannot": {"public": true},
	} {
		r := owner.do("POST", clientsPath, presetClient(domain, immich, "https://photos.example.com", changes))
		details, _ := r.Body["details"].(map[string]any)
		if r.Status != 400 || details["field"] != "preset" || !strings.Contains(string(r.Raw), why) {
			t.Errorf("%v: %d %s", changes, r.Status, r.Raw)
		}
	}

	// What is asked replaces what the preset says.
	path, _ := mustCreateClient(t, owner, presetClient(domain, immich, "https://photos.example.com", map[string]any{"pkce": false, "callback_addresses": []string{"https://photos.example.com/auth/login"}}))
	r := owner.do("PUT", path, map[string]any{"name": "Photos", "domain_id": domain})
	if r.Status != 200 || r.Body["preset"] != "immich" || r.Body["pkce"] != false || len(strs(r.Body["callback_addresses"])) != 1 {
		t.Errorf("after an update: %d %s", r.Status, r.Raw)
	}
	if r := owner.do("PUT", path, map[string]any{"name": "Photos", "domain_id": domain, "preset": "grafana"}); r.Status != 400 {
		t.Errorf("another preset: %d %s", r.Status, r.Raw)
	}

	generic, _ := mustCreateClient(t, owner, cloudClient(domain, nil))
	if r := owner.do("GET", generic, nil); r.Body["preset"] != "" {
		t.Errorf("without a preset: %s", r.Raw)
	}
}

func TestAClientWhoseAppNeedsAnEmailNamesTheUsersWithoutOne(t *testing.T) {
	t.Parallel()
	e, owner, domain := oidcAccessEnv(t)
	for _, name := range []string{"erin", "frank", "grace"} {
		e.addUser(name, "family")
	}
	e.shareEmail(map[string]string{testUser: "owner@example.com", "erin": "erin@example.com", "frank": "Shared@example.com", "grace": "shared@example.com"})

	immich := presetNamed(t, owner, "immich")
	path, _ := mustCreateClient(t, owner, presetClient(domain, immich, "https://photos.example.com", restrictedTo([]int64{e.userID("dave")}, "family")))
	if got := clientWarnings(owner.do("GET", path, nil)); fmt.Sprint(got) != "[no_email [carol dave frank grace]]" {
		t.Errorf("warnings: %v", got)
	}
	// Those who cannot sign in anyway are not named.
	mustRoute(t, owner, "POST", userPath(e.userID("dave"), "/disable"), nil)
	if r, _ := resetLink(t, owner, e.userID("frank"), "password"); r.Status != 200 {
		t.Fatalf("reset: %d %s", r.Status, r.Raw)
	}
	if got := clientWarnings(owner.do("GET", path, nil)); fmt.Sprint(got) != "[no_email [carol grace]]" {
		t.Errorf("warnings with a Disabled User and a Reset link: %v", got)
	}
	if r := owner.do("PUT", path, map[string]any{"name": "Photos", "domain_id": domain, "auth": store.AuthRestricted, "allow_list": map[string]any{"users": []int64{e.userID("erin")}}}); len(clientWarnings(r)) != 0 {
		t.Errorf("open to a User with an e-mail: %s", r.Raw)
	}
	for _, body := range []map[string]any{
		cloudClient(domain, nil),
		presetClient(domain, presetNamed(t, owner, "nextcloud"), "https://files.example.com", map[string]any{"client_id": "files"}),
	} {
		path, _ := mustCreateClient(t, owner, body)
		if got := clientWarnings(owner.do("GET", path, nil)); len(got) != 0 {
			t.Errorf("%v, which needs no e-mail: %v", body["name"], got)
		}
	}
}
