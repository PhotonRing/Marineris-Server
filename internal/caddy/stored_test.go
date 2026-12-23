package caddy

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
)

func TestReaddressLeadsToTheListenerByItsPresentName(t *testing.T) {
	t.Parallel()
	now := baseInput().Env
	now.MarinerisUpstream = "marineris-ui:8080"
	for name, change := range map[string]func(*Input){
		"behind Authelia":     func(in *Input) { in.Settings.UIProtectWithAuthelia = true },
		"not behind Authelia": func(in *Input) { in.Settings.UIProtectWithAuthelia = false },
		"without rate limits": func(in *Input) {
			in.Settings.DefaultRateLimit, in.Settings.LoginRateLimit = store.RateLimit{}, store.RateLimit{}
		},
	} {
		in := baseInput()
		change(&in)
		// Routes to the same address, as a container and as a URL.
		in.Routes = append(in.Routes,
			&store.Route{ID: 6, Name: "same", Host: "a.example.com", Kind: store.RouteContainer, Target: store.RouteTarget{Container: "marineris", Port: 8080}, Auth: store.AuthNone, Enabled: true},
			&store.Route{ID: 7, Name: "same protected", Host: "b.example.com", Kind: store.RouteContainer, Target: store.RouteTarget{Container: "marineris", Port: 8080}, Auth: store.AuthAuthelia, Enabled: true},
			&store.Route{ID: 8, Name: "same by URL", Host: "c.example.com", Kind: store.RouteExternal, Target: store.RouteTarget{URL: "http://marineris:8080"}, Auth: store.AuthNone, Enabled: true})
		old, err := Build(in)
		if err != nil {
			t.Fatal(err)
		}
		in.Env = now
		want := build(t, in)
		var got map[string]any
		if err := json.Unmarshal(now.Readdress(old), &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: not what is generated now:\n%s", name, now.Readdress(old))
		}
		if n := strings.Count(string(now.Readdress(old)), `"dial": "marineris:8080"`); n != 3 {
			t.Errorf("%s: %d routes keep their address, want 3", name, n)
		}
		if again := now.Readdress(now.Readdress(old)); string(again) != string(now.Readdress(old)) {
			t.Errorf("%s: a second time changes it", name)
		}
		in.Env = baseInput().Env
		if string(in.Env.Readdress(old)) != string(old) {
			t.Errorf("%s: changed under the same name", name)
		}
	}
}

// Whatever wrote the configuration, the identity headers of a request to
// Marineris's listener come from Authelia's answer only.
func TestReaddressKeepsTheIdentityHeadersToAuthelia(t *testing.T) {
	t.Parallel()
	const portal = `{"handle":[{"handler":"subroute","routes":[{"handle":[{"handler":"reverse_proxy","upstreams":[{"dial":"authelia:9091"}]}]}]}]}`
	site := func(chain string) string {
		return `{"apps":{"http":{"servers":{"edge":{"routes":[{"handle":[{"handler":"subroute","routes":[{"handle":[` + chain + `]}]}]},` + portal + `]}}}}}`
	}
	env := baseInput().Env
	env.MarinerisUpstream = "marineris-ui:8080"
	const drop = `{"handler":"headers","request":{"delete":["Remote-User","Remote-Groups","Remote-Email","Remote-Name"]}},`
	const limit = `{"handler":"rate_limit"},`
	to := func(name string) string {
		return `{"handler":"reverse_proxy","upstreams":[{"dial":"` + name + `:8080"}]}`
	}
	for old, want := range map[string]string{
		to("marineris"):                site(drop + to("marineris-ui")),
		limit + to("marineris"):        site(limit + drop + to("marineris-ui")),
		limit + drop + to("marineris"): site(limit + drop + to("marineris-ui")),
	} {
		var compact bytes.Buffer
		if err := json.Compact(&compact, env.Readdress([]byte(site(old)))); err != nil {
			t.Fatal(err)
		}
		if got := compact.String(); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", old, got, want)
		}
	}
	for _, same := range []string{"", "{", "[]", `{"old": true}`, site(to("other")), strings.Replace(site(to("marineris")), "authelia:9091", "other:1", 1)} {
		if got := string(env.Readdress([]byte(same))); got != same {
			t.Errorf("%s became %s", same, got)
		}
	}
}
