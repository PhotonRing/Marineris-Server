package api

import (
	"context"
	"time"

	"github.com/photonring/marineris-server/internal/crowdsec"
)

// What keeps Marineris from using CrowdSec: it fails, or compose.yml is older
// than this version and does not connect the two. Traffic passes either way.

// inspectWait bounds the look at CrowdSec's container.
const inspectWait = time.Second

// oldCompose tells whether the containers were created from a compose.yml that
// does not connect Marineris and CrowdSec: Marineris is not on its network, or
// CrowdSec's container lacks the folder they share. When Docker does not tell,
// the answer is no.
func (s *Server) oldCompose(ctx context.Context) bool {
	if _, apart := s.CrowdSec.(noCrowdSec); apart {
		return true
	}
	if s.Docker == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, inspectWait)
	defer cancel()
	d, err := s.Docker.Inspect(ctx, crowdsec.Container)
	return err == nil && !readsSharedFolder(d)
}

// crowdsecProblem is what keeps Marineris from using CrowdSec now, nil when
// nothing does. CrowdSec has wait to answer.
func (s *Server) crowdsecProblem(ctx context.Context, wait time.Duration) *Error {
	if s.oldCompose(ctx) {
		return oldComposeError()
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	if err := s.CrowdSec.Check(ctx); err != nil {
		s.Log.Warn("CrowdSec cannot be used", "err", err)
		return crowdsecError(err)
	}
	return nil
}
