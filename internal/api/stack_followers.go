package api

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updates"
)

// followersBefore describes the services of a stack that are cut off when
// another is recreated, before that (updates.Followers).
func (s *Server) followersBefore(ctx context.Context, st *store.Stack, env string, accepted []stacks.Acceptance) (*updates.Followers, error) {
	if s.updates == nil {
		return nil, nil
	}
	f, err := s.updates.Followers(ctx, stacks.Definition{Name: st.Name, Compose: []byte(st.Compose), Env: []byte(env), Accepted: accepted})
	if err != nil {
		return nil, dockerErr(err)
	}
	return f, nil
}

// recreatedToo is what the audit log says of a deployment and its followers.
func recreatedToo(followers []string, err error) string {
	var out []string
	if len(followers) > 0 {
		out = append(out, "recreated too: "+strings.Join(followers, ", "))
	}
	if err != nil {
		out = append(out, err.Error())
	}
	return strings.Join(out, "; ")
}

// leftBehind says which followers were not recreated, though the services they
// follow were.
func leftBehind(err error) error {
	if err == nil {
		return nil
	}
	return &Error{Status: http.StatusBadGateway, Code: "docker",
		Message: "recreated, but not every service that shares its network, IPC or PID namespace: " + strings.ReplaceAll(err.Error(), "\n", "; ")}
}

// startsAgain tells whether an action gives new namespaces to one of the
// containers chosen: to start one that runs changes nothing.
func startsAgain(before []docker.Container, action string, chosen func(docker.Container) bool) bool {
	return slices.ContainsFunc(before, func(c docker.Container) bool {
		return chosen(c) && (action == "restart" || action == "start" && c.State != "running")
	})
}

// restartFollowers restarts the followers of services whose containers were just
// started or restarted: Docker gave these new namespaces. before are the
// containers as they were: those that did not run are left so.
func (s *Server) restartFollowers(ctx context.Context, r *http.Request, rc *reqCtx, st *store.Stack, before []docker.Container, services []string) error {
	images := stacks.InOrder(s.storedImages(ctx, st))
	followers := stacks.WithFollowers(images, services)
	for _, i := range images {
		if slices.Contains(services, i.Service) || !slices.Contains(followers, i.Service) {
			continue
		}
		for _, c := range before {
			if c.Stack != st.Name || c.Service != i.Service || c.State != "running" {
				continue
			}
			err := s.Docker.Action(ctx, c.Name, "restart")
			details := errString(err)
			if err == nil {
				details = "follows " + strings.Join(services, ", ")
			}
			s.audit(r, rc, "container.restart", c.Name, err == nil, details)
			if err != nil {
				return dockerErr(err)
			}
		}
	}
	return nil
}

// ownInOrder returns the containers of a stack, each after those of the services
// it needs: one that shares a namespace only starts once the other runs.
func (s *Server) ownInOrder(ctx context.Context, st *store.Stack, all []docker.Container) []docker.Container {
	images := stacks.InOrder(s.storedImages(ctx, st))
	place := func(c docker.Container) int {
		if n := slices.IndexFunc(images, func(i stacks.ServiceImage) bool { return i.Service == c.Service }); n >= 0 {
			return n
		}
		return len(images) // its service is no longer in the file
	}
	own := slices.DeleteFunc(slices.Clone(all), func(c docker.Container) bool { return c.Stack != st.Name })
	slices.SortStableFunc(own, func(a, b docker.Container) int { return place(a) - place(b) })
	return own
}

// addFollowers tells of each service which others follow it.
func (s *Server) addFollowers(ctx context.Context, st *store.Stack, services []serviceView) {
	if s.Stacks == nil {
		return
	}
	images := s.storedImages(ctx, st)
	for i := range services {
		v := &services[i]
		followers := stacks.WithFollowers(images, []string{v.Name})
		for _, other := range services {
			if other.Name != v.Name && len(other.Containers) > 0 && slices.Contains(followers, other.Name) {
				v.Followers = append(v.Followers, other.Name)
			}
		}
	}
}
