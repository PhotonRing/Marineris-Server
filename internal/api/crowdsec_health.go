package api

import (
	"context"
	"net/http"
	"time"

	"github.com/photonring/marineris-server/internal/crowdsec"
)

// What keeps Marineris from using CrowdSec: it fails, or compose.yml is older
// than this version and does not connect the two. Traffic passes either way.

const (
	// dashboardWait is how long the Dashboard waits for CrowdSec.
	dashboardWait = 2 * time.Second
	// inspectWait bounds the look at CrowdSec's container.
	inspectWait = time.Second
)

const codeOldCompose = "old_compose"

// oldComposeError is no failure of CrowdSec: Bans are decided and enforced as
// before, but Marineris can neither ask for them nor give anything. A new one
// each time, since callers say in its message what was not done.
func oldComposeError() *Error {
	return &Error{Status: http.StatusConflict, Code: codeOldCompose,
		Message: "compose.yml is older than this version of Marineris: replace it with the one of this version, then run “docker compose up -d”"}
}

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

type crowdsecAlert struct{ level, message string }

// crowdsecAlert is what the Dashboard says of CrowdSec, nil when all is well.
// Turned off, CrowdSec still runs and answers: that is not a failure.
func (s *Server) crowdsecAlert(ctx context.Context) *crowdsecAlert {
	failed := s.crowdsecProblem(ctx, dashboardWait)
	if failed == nil {
		return nil
	}
	if failed.Code == codeOldCompose {
		return &crowdsecAlert{"info", "compose.yml is older than this version of Marineris. Everything works as before, but the CrowdSec page needs the new one."}
	}
	return &crowdsecAlert{"warning", failed.Message + ". Your routes still work, but Bans cannot be seen or lifted until this is repaired."}
}
