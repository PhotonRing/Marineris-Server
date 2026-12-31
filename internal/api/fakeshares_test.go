package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
)

// fakeShares is the Docker that the real stack manager asks who uses a volume.
type fakeShares struct {
	host   string
	docker *fakeDocker
	// mounts are the volumes of the containers, by container.
	mounts map[string][]string
	// deletes: RecreateShares gets to delete the shares, then answers err.
	deletes bool
	err     error
	// made are the volumes that Compose has made again when it fails with err.
	made []docker.Volume
}

// withShares gives the server volumes to compare, and containers that mount them.
func (e *env) withShares(t *testing.T, volumes []docker.Volume, mounts map[string][]string) *fakeShares {
	t.Helper()
	f := &fakeShares{docker: e.docker, mounts: mounts, deletes: true}
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.51")
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(r.URL.Path, "/containers/json") {
			_ = json.NewEncoder(w).Encode(map[string]string{"ApiVersion": "1.51", "MinAPIVersion": "1.24", "OSType": "linux", "Os": "linux"})
			return
		}
		out := []any{}
		for _, c := range e.engine.list() {
			held := []any{}
			for _, v := range f.mounts[c.Name] {
				held = append(held, map[string]any{"Type": "volume", "Name": v, "Destination": "/" + v})
			}
			out = append(out, map[string]any{"Id": c.ID, "Names": []string{"/" + c.Name}, "State": c.State, "Mounts": held, "Labels": map[string]string{
				"com.docker.compose.project": c.Stack, "com.docker.compose.service": c.Service, "com.docker.compose.oneoff": "False", "com.docker.compose.config-hash": "h"}})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(engine.Close)
	f.host = "tcp://" + strings.TrimPrefix(engine.URL, "http://")
	e.docker.mu.Lock()
	e.docker.volumes = volumes
	e.docker.mu.Unlock()
	e.stacks.server, e.stacks.shares = e.docker, f
	return f
}

func (f *fakeStacks) ShareChanges(ctx context.Context, name string, c, e []byte, service string) (stacks.ShareChanges, error) {
	return f.manager().ShareChanges(ctx, name, c, e, service)
}

// RecreateShares deletes the shares, which are then as if never created, and
// replaces the containers of the services that use them.
func (f *fakeStacks) RecreateShares(ctx context.Context, d stacks.Definition, service string, confirmed stacks.ShareChanges) (stacks.RecreatedShares, error) {
	var out stacks.RecreatedShares
	if _, err := f.manager().Deployable(ctx, d.Name, d.Compose, d.Env, d.Accepted); err != nil {
		return out, err
	}
	now, err := f.ShareChanges(ctx, d.Name, d.Compose, d.Env, service)
	if err != nil {
		return out, err
	}
	if !now.Same(&confirmed) {
		return out, &stacks.SharesChangedError{Now: now}
	}
	f.record("shares:" + d.Name + "/" + service)
	if !f.shares.deletes {
		return out, f.shares.err
	}
	declared, err := f.DeclaredVolumes(ctx, d.Name, d.Compose, d.Env)
	if err != nil {
		return out, err
	}
	users := []string{service}
	f.shares.docker.mu.Lock()
	for _, v := range declared {
		if !slices.Contains(now.Shares, v.Key) {
			continue
		}
		out.Volumes = append(out.Volumes, v.Name)
		f.shares.docker.volumes = slices.DeleteFunc(f.shares.docker.volumes, func(o docker.Volume) bool { return o.Name == v.Name })
		for _, c := range f.engine.list() {
			if c.Stack == d.Name && slices.Contains(f.shares.mounts[c.Name], v.Name) && !slices.Contains(users, c.Service) {
				users, out.Services = append(users, c.Service), append(out.Services, c.Service)
			}
		}
	}
	f.shares.docker.mu.Unlock()
	if service == "" {
		users, out.Services = nil, nil
	}
	images, err := f.toRun(ctx, d.Name, d.Compose, d.Env, users)
	if err != nil {
		return out, err
	}
	if f.shares.err != nil {
		f.shares.docker.mu.Lock()
		f.shares.docker.volumes = append(f.shares.docker.volumes, f.shares.made...)
		f.shares.docker.mu.Unlock()
		return out, f.shares.err
	}
	return out, f.engine.replace(d.Name, images, true)
}
