package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/photonring/marineris-server/internal/stacks"
)

// A deployment that has to make a Network share again stops the services that use
// it: it is asked first, with their names, and done when the request comes again
// with these names (stacks.RecreateShares).

const (
	codeShareChanged = "share_changed"
	codeShareInUse   = "share_in_use"
)

// confirmedShares reads what the body of a deployment confirms, nil when nothing.
func confirmedShares(r *http.Request) (*stacks.ShareChanges, error) {
	if r.ContentLength == 0 {
		return nil, nil
	}
	var req struct {
		ConfirmedShares *stacks.ShareChanges `json:"confirmed_shares"`
	}
	err := decode(r, &req)
	return req.ConfirmedShares, err
}

// askShares is the question: the details say what the answer has to confirm.
func askShares(changes stacks.ShareChanges) error {
	return &Error{Status: http.StatusConflict, Code: codeShareChanged, Details: changes,
		Message: "a Network share of this stack changed: applying it stops the services that use it for a moment, and has to be confirmed. Nothing was stopped"}
}

// isAboutShares tells whether a deployment did nothing because of a changed share.
func isAboutShares(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Code == codeShareChanged || e.Code == codeShareInUse)
}

// sharesToRecreate returns the changed Network shares that a deployment makes
// again, none most often. It is an error when they were not confirmed, or when
// they cannot be: nothing was stopped yet.
func (s *Server) sharesToRecreate(ctx context.Context, r *http.Request, rc *reqCtx, d deployment, def stacks.Definition) (stacks.ShareChanges, error) {
	none := stacks.ShareChanges{}
	if d.renamed { // it leaves the shares as they are
		return none, nil
	}
	changes, err := s.Stacks.ShareChanges(ctx, def.Name, def.Compose, def.Env, d.service)
	var held *stacks.ShareHeldError
	if err == nil && len(changes.Shares) == 0 {
		return none, nil
	}
	if err == nil || errors.As(err, &held) {
		// What the policy refuses, the deployment says.
		if review, rerr := s.reviewStack(ctx, def.Name, string(def.Compose), string(def.Env), def.Accepted); rerr != nil || review.Err() != nil {
			return none, nil //nolint:nilerr // as above
		}
	}
	switch {
	case held != nil:
		err = &Error{Status: http.StatusConflict, Code: codeShareInUse, Message: held.Error()}
	case err != nil:
		err = dockerErr(err)
	default:
		if locked(d.st) {
			if err := s.ownerOnly(r, rc, def.Name, "a Network share of this stack changed, and the Owner accepted unsafe settings of the stack: only the Owner can apply the change"); err != nil {
				return none, err
			}
		}
		if !changes.Same(d.confirmed) {
			return none, askShares(changes)
		}
		return changes, nil
	}
	action, target := "stack.deploy", def.Name
	if d.service != "" {
		action, target = "stack.recreate", def.Name+"/"+d.service
	}
	s.audit(r, rc, action, target, false, err.Error())
	return none, err
}

// recreateShares does what was confirmed, and returns the services recreated
// besides the one asked for. Each share made again is in the audit log by the name
// of its volume alone: its options can hold a password.
func (s *Server) recreateShares(ctx context.Context, r *http.Request, rc *reqCtx, def stacks.Definition, service string, confirmed stacks.ShareChanges) ([]string, error) {
	done, err := s.Stacks.RecreateShares(ctx, def, service, confirmed)
	for _, volume := range done.Volumes {
		s.audit(r, rc, "volume.recreate", volume, err == nil, "")
	}
	var changed *stacks.SharesChangedError
	if errors.As(err, &changed) {
		return nil, askShares(changed.Now)
	}
	return done.Services, err
}
