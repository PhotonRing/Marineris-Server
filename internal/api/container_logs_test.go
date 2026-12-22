package api

import (
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

// Caddy and Authelia may quote an Override in their logs: these are read by
// those who may see it, whatever the container is called by.
func TestWhoMayReadTheLogsOfCaddyAndAuthelia(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.completeSetup()
	e.setAutheliaProtection(true)
	e.addUser("bob", store.GroupAdmins)
	e.addUser("erin", store.GroupAdmins, store.GroupProxyAdmins)
	id := func(c string) string { return strings.Repeat(c, 64) }
	e.docker.system = []docker.Container{
		{ID: id("1"), Name: "marineris-caddy", Service: "caddy", System: true},
		// Compose renames a container while it replaces it.
		{ID: id("2"), Name: "0123456789ab_marineris-authelia", Service: "authelia", System: true},
		{ID: id("3"), Name: "marineris-authelia"},
		{ID: id("4"), Name: "eager_curie", Helper: true}, // validates a configuration
		{ID: id("5"), Name: "marineris", Service: "marineris", System: true},
		{ID: id("6"), Name: "blog-caddy-1", Service: "caddy", Stack: "blog"}, // someone's own
	}
	secret := map[string]bool{"1": true, "2": true, "3": true, "4": true}
	for user, seesAll := range map[string]bool{testUser: true, "erin": true, "bob": false} {
		c := e.autheliaClient(user)
		hidden := map[any]bool{}
		for _, item := range c.do("GET", "/api/containers", nil).array() {
			hidden[item["name"]] = item["logs_hidden"] == true
		}
		for _, ct := range e.docker.system {
			allowed := seesAll || !secret[ct.ID[:1]]
			if hidden[ct.Name] == allowed {
				t.Errorf("%s: logs of %s hidden=%v in the list", user, ct.Name, hidden[ct.Name])
			}
			for _, ref := range []string{ct.Name, ct.ID, ct.ID[:12], ct.ID[:1]} {
				r := c.do("GET", "/api/containers/"+ref+"/logs", nil)
				switch {
				case allowed && (r.Status != 200 || r.Body["logs"] != "log line of "+ct.ID):
					t.Errorf("%s reads %s: %d %s", user, ref, r.Status, r.Raw)
				case !allowed && (!refused(r) || !strings.Contains(string(r.Raw), "may quote an Override")):
					t.Errorf("%s reads %s: %d %s", user, ref, r.Status, r.Raw)
				}
			}
		}
	}
	assertAudit(t, e, "not_allowed GET /api/containers/{id}/logs false")
}
