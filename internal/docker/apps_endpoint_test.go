package docker

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// Rejoining the apps network changes the aliases of a container and keeps the
// settings its owner chose, such as a fixed address.
func TestRejoiningTheAppsNetworkKeepsItsOtherSettings(t *testing.T) {
	var calls []string
	var joined map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.51")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/marineris-caddy/json"):
			_, _ = io.WriteString(w, `{"Id": "f00d", "Name": "/marineris-caddy", "NetworkSettings": {"Networks": {
				"edge": {"Aliases": ["other"]},
				"marineris-apps": {"Aliases": ["caddy"], "IPAMConfig": {"IPv4Address": "172.30.0.9"}, "DriverOpts": {"a": "b"}, "GwPriority": 7, "IPAddress": "172.30.0.9"}}}}`)
		case strings.HasSuffix(r.URL.Path, "/containers/alone/json"):
			_, _ = io.WriteString(w, `{"Id": "cafe", "Name": "/alone", "NetworkSettings": {"Networks": {}}}`)
		case r.Method == http.MethodPost:
			calls = append(calls, r.URL.Path[strings.Index(r.URL.Path, "/networks"):])
			if strings.HasSuffix(r.URL.Path, "/connect") {
				_ = json.NewDecoder(r.Body).Decode(&joined)
			}
		}
	}))
	defer srv.Close()
	c, err := New("tcp://"+srv.Listener.Addr().String(), "marineris-apps", []string{"marineris-caddy"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if at, err := c.AppsEndpoint(ctx, "alone"); err != nil || at.Joined {
		t.Errorf("a container that is not on it: %+v %v", at, err)
	}
	at, err := c.AppsEndpoint(ctx, "marineris-caddy")
	if err != nil || !at.Joined || !reflect.DeepEqual(at.Aliases, []string{"caddy"}) {
		t.Fatalf("%+v %v", at, err)
	}
	at.Aliases = append(at.Aliases, "auth.example.com")
	if err := c.LeaveApps(ctx, "marineris-caddy"); err != nil {
		t.Fatal(err)
	}
	if err := c.JoinApps(ctx, "marineris-caddy", at); err != nil {
		t.Fatal(err)
	}
	if want := []string{"/networks/marineris-apps/disconnect", "/networks/marineris-apps/connect"}; !reflect.DeepEqual(calls, want) {
		t.Errorf("calls %v", calls)
	}
	to, _ := joined["EndpointConfig"].(map[string]any)
	if joined["Container"] != "marineris-caddy" || !reflect.DeepEqual(to["Aliases"], []any{"caddy", "auth.example.com"}) ||
		!reflect.DeepEqual(to["IPAMConfig"], map[string]any{"IPv4Address": "172.30.0.9"}) ||
		!reflect.DeepEqual(to["DriverOpts"], map[string]any{"a": "b"}) || to["GwPriority"] != 7.0 {
		t.Errorf("joined with %v", joined)
	}
}
