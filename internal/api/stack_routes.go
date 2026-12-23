package api

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

// A route names a container, and that name changes with the stack's. A stopped
// stack has no container to ask: what the file calls them tells whose a name is.
// So routes follow a rename at once, in the same transaction, and what happens
// to the deployment that comes next does not matter to them. Compose puts new
// containers only on the networks of the file: attachRouted does the rest after
// each deployment, and attachAgain after each replacement of an Update.

// containerNames is what the containers of a stack are called.
type containerNames struct {
	stack string
	fixed map[string]string // container_name by service, "" without one
}

func (s *Server) containerNames(ctx context.Context, stack, compose, env string) containerNames {
	n := containerNames{stack, map[string]string{}}
	for _, i := range s.Stacks.Images(ctx, stack, []byte(compose), []byte(env)) {
		n.fixed[i.Service] = i.ContainerName
	}
	return n
}

// of names a container of a service, "" when the file has no such service.
func (n containerNames) of(service, number string) string {
	fixed, ok := n.fixed[service]
	if !ok {
		return ""
	}
	return cmp.Or(fixed, n.stack+"-"+service+"-"+number)
}

// number is that of a container of a service, from its default name.
func (n containerNames) number(service, container string) (string, bool) {
	number, ok := strings.CutPrefix(container, n.stack+"-"+service+"-")
	i, err := strconv.Atoi(number)
	return number, ok && err == nil && i > 0 && strconv.Itoa(i) == number
}

// find tells which service gives a container its name.
func (n containerNames) find(container string) (service, number string, found bool) {
	for service, fixed := range n.fixed {
		if fixed == container {
			return service, "1", true
		}
		if number, ok := n.number(service, container); ok {
			return service, number, true
		}
	}
	return "", "", false
}

// renamedContainers returns the function that gives the name a container of the
// stack st takes once it is next, and any other name as it is. cs are the
// containers of the server. A name that another deployed stack gives too, while
// nothing runs under it, could be either's: it stays.
func (s *Server) renamedContainers(ctx context.Context, st, next *store.Stack, env string, cs []docker.Container) (func(string) string, error) {
	list, err := s.Store.ListStacks(ctx)
	if err != nil {
		return nil, err
	}
	var others []containerNames
	for _, other := range list {
		if other.Name == st.Name || other.DeployedAt == nil {
			continue
		}
		env, err := s.stackEnv(other)
		if err != nil {
			env = "" // its names without a variable are known all the same
		}
		others = append(others, s.containerNames(ctx, other.Name, other.Compose, env))
	}
	before, after := s.containerNames(ctx, st.Name, st.Compose, env), s.containerNames(ctx, next.Name, next.Compose, env)
	return func(container string) string {
		service, number, found := "", "", false
		if i := slices.IndexFunc(cs, func(c docker.Container) bool { return c.Name == container }); i >= 0 {
			if cs[i].Stack != st.Name {
				return container
			}
			// Its file can have changed since: Docker knows its service.
			service, found = cs[i].Service, true
			if number, _ = before.number(service, container); number == "" {
				number = "1"
			}
		} else if service, number, found = before.find(container); found {
			for _, other := range others {
				if _, _, too := other.find(container); too {
					return container
				}
			}
		}
		if !found {
			return container
		}
		return cmp.Or(after.of(service, number), container)
	}, nil
}

// attachAgain puts new containers of a stack where those they replace were on the
// apps network, with a route or not: containers names these. attachRouted then
// does the rest. The stack runs all the same when it fails.
func (s *Server) attachAgain(ctx context.Context, stack string, containers []string) {
	for _, c := range containers {
		if err := s.Docker.ConnectToApps(ctx, c); err != nil {
			s.Log.Warn("putting a container back on the apps network failed", "stack", stack, "err", err)
		}
	}
	s.attachRouted(ctx, stack)
}

// attachRouted puts the containers of a stack that was just deployed on the apps
// network, when a route that is on leads to them and Caddy has no other way
// there: nobody has to save the route again.
func (s *Server) attachRouted(ctx context.Context, stack string) {
	if s.Docker == nil {
		return
	}
	cs, err := s.Docker.List(ctx)
	if err != nil {
		s.Log.Warn("the networks of a deployed stack were not checked", "err", err)
		return
	}
	routes, err := s.Store.ListRoutes(ctx)
	if err != nil {
		s.Log.Warn("the networks of a deployed stack were not checked", "err", err)
		return
	}
	routed := map[string]bool{}
	for _, rt := range routes {
		if rt.Kind == store.RouteContainer && rt.Enabled {
			routed[rt.Target.Container] = true
		}
	}
	var caddy []string // its networks
	for _, c := range cs {
		if c.Name == s.Config.CaddyContainer {
			caddy = c.Networks
		}
	}
	for _, c := range cs {
		if c.Stack != stack || !routed[c.Name] || c.Routable ||
			slices.ContainsFunc(c.Networks, func(n string) bool { return slices.Contains(caddy, n) }) {
			continue
		}
		// The deployment stands all the same.
		if err := s.Docker.ConnectToApps(ctx, c.Name); err != nil {
			s.Log.Warn("attaching a container to the apps network failed", "container", c.Name, "err", err)
		}
	}
}
