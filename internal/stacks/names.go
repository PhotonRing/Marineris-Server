package stacks

import (
	"context"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
)

// OwnProject is a name no stack takes, even when Marineris runs under another
// Compose project name.
const OwnProject = "marineris"

// Reasons CheckName refuses a stack name for.
var (
	ErrOwnProject        = errors.New("this is the name of Marineris's own Compose project: no stack can use it, and one already stored under it can only be opened and deleted")
	ErrOwnProjectUnknown = errors.New("Docker does not answer: the name of Marineris's own Compose project could not be checked")
)

// ownVolumeName tells whether Compose would give this name to a volume of
// Marineris, of this version or a later one: its project, "_" and a key. The
// keys of deploy/compose.yml never hold "_", which leaves their default names
// to the volumes of a stack called <project>_something.
func ownVolumeName(name string, projects map[string]bool) bool {
	i := strings.LastIndex(name, "_")
	return i > 0 && (name[:i] == OwnProject || projects[name[:i]])
}

// projectsOf returns the Compose projects of Marineris's own containers among
// cs, and remembers them: they do not change while Marineris runs.
func (m *Manager) projectsOf(cs []docker.Container) map[string]bool {
	projects := map[string]bool{}
	for _, c := range cs {
		if c.System && c.Stack != "" {
			projects[c.Stack] = true
		}
	}
	if len(projects) > 0 {
		m.mu.Lock()
		m.ownProjects = maps.Clone(projects)
		m.mu.Unlock()
	}
	return projects
}

// OwnProjects returns the names no stack can use: OwnProject and the Compose
// project Marineris really runs under. When Docker does not answer it is the
// last one seen; if there is none, the error is ErrOwnProjectUnknown and the
// names are still those known.
func (m *Manager) OwnProjects(ctx context.Context) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cs, err := m.docker.List(ctx)
	return m.ownProjectsAmong(cs, err == nil)
}

// ownProjectsAmong is OwnProjects for the containers Docker listed, if it
// answered.
func (m *Manager) ownProjectsAmong(cs []docker.Container, answered bool) (map[string]bool, error) {
	var names map[string]bool
	if answered {
		names = m.projectsOf(cs)
	} else {
		m.mu.Lock()
		names = maps.Clone(m.ownProjects)
		m.mu.Unlock()
		if names == nil {
			return map[string]bool{OwnProject: true}, ErrOwnProjectUnknown
		}
	}
	names[OwnProject] = true
	return names, nil
}

// CheckName tells whether a stack may act on Docker under this name:
// ErrOwnProject when it is Marineris's, ErrOwnProjectUnknown when that cannot
// be told.
func (m *Manager) CheckName(ctx context.Context, name string) error {
	if name == OwnProject {
		return ErrOwnProject // whatever Docker says
	}
	names, err := m.OwnProjects(ctx)
	if names[name] {
		return ErrOwnProject
	}
	return err
}
