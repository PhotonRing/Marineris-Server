package stacks

import (
	"context"

	"github.com/photonring/marineris-server/internal/docker"
)

// Survey is what Docker answered at one moment, to check any number of stacks
// without asking it again.
type Survey struct {
	manager *Manager
	own     map[string]bool
	server  *Server // nil when Docker did not answer
}

// Survey completes the containers Docker listed (nil when it did not answer)
// with the networks and volumes the policy needs.
func (m *Manager) Survey(ctx context.Context, containers []docker.Container) *Survey {
	s := &Survey{manager: m}
	// Without an answer, the names that are known.
	s.own, _ = m.ownProjectsAmong(containers, containers != nil)
	if containers == nil {
		return s
	}
	if server, err := m.existingAround(ctx, containers); err == nil {
		s.server = &server
	}
	return s
}

// Complete tells whether Docker gave everything Check needs.
func (s *Survey) Complete() bool { return s.server != nil }

// OwnProject tells whether a name is that of Marineris's own Compose project.
func (s *Survey) OwnProject(name string) bool { return s.own[name] }

// Check is Manager.Check with the answers of the survey, which must be
// complete.
func (s *Survey) Check(ctx context.Context, name string, composeYAML, env []byte) ([]Violation, error) {
	project, vs, err := s.manager.parse(ctx, name, composeYAML, env)
	if project == nil {
		return vs, err
	}
	pol := s.manager.policy(name)
	pol.Server = *s.server
	return Check(project, pol), nil
}
