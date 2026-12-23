package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
)

// What the Owner accepts of an Unsafe stack. The rules (what matches, what is
// kept) are package stacks's; here is where acceptances are kept and who gives
// them.

var errStackChanged = &Error{Status: http.StatusConflict, Code: "stack_changed",
	Message: "the stack changed meanwhile, nothing was saved: reload it and try again"}

// acceptances returns what the Owner accepted for a stack.
func (s *Server) acceptances(st *store.Stack) ([]stacks.Acceptance, error) {
	if st.Acceptances == "" {
		return nil, nil
	}
	b, err := s.Box.Open(st.Acceptances, acceptancesContext(st.Name))
	if err != nil {
		return nil, err
	}
	var out []stacks.Acceptance
	return out, json.Unmarshal(b, &out)
}

// sealAcceptances prepares acceptances for the store: like .env, whose values
// they can hold, they are encrypted at rest.
func (s *Server) sealAcceptances(name string, list []stacks.Acceptance) (string, error) {
	if len(list) == 0 {
		return "", nil
	}
	b, err := json.Marshal(list)
	if err != nil {
		return "", err
	}
	return s.Box.Seal(b, acceptancesContext(name))
}

func acceptancesContext(name string) string { return "stack-acceptances:" + name }

// stackVersion identifies the content of a stack.
func stackVersion(compose, env string) string {
	b, _ := json.Marshal([]string{compose, env}) // strings always encode
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// reviewStack checks a stack and compares its findings with what the Owner
// accepted.
func (s *Server) reviewStack(ctx context.Context, name, compose, env string, accepted []stacks.Acceptance) (stacks.Review, error) {
	vs, err := s.Stacks.Check(ctx, name, []byte(compose), []byte(env))
	if err != nil {
		return stacks.Review{}, err
	}
	if err := s.Stacks.CheckName(ctx, name); errors.Is(err, stacks.ErrOwnProject) {
		vs = append(vs, stacks.Violation{Setting: "name", Value: name, Message: err.Error(), Level: stacks.Refused})
	}
	return stacks.NewReview(vs, accepted), nil
}

// saveStack stores a new file and sealed .env for the stack that was read, and
// drops the acceptances that match no finding any more. Every edit of a stack
// ends here. When the file could not be fully checked they all stay: the next
// save that can be checked drops them. It also returns the services that are no
// longer updated automatically because the stack has an unsafe setting.
func (s *Server) saveStack(ctx context.Context, read *store.Stack, compose, env string, review stacks.Review) (st *store.Stack, automaticOff []string, err error) {
	accepted, err := s.acceptances(read)
	if err != nil {
		return nil, nil, err
	}
	next := *read
	next.Compose, next.Env = compose, env
	if next.Acceptances, err = s.sealAcceptances(read.Name, stacks.KeepAccepted(review.Findings, accepted)); err != nil {
		return nil, nil, err
	}
	off, err := s.Store.UpdateStack(ctx, read, &next, serviceNames(compose), safetyOf(&next, review))
	if err != nil {
		return nil, nil, err
	}
	s.auditAutomaticOff(ctx, next.Name, off)
	return &next, off.Unsafe, nil
}

// handleStackAccept accepts every unsafe setting of a stack, for the Owner. The
// request repeats what they were shown: if the stack is no longer that, nothing
// is accepted.
func (s *Server) handleStackAccept(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req struct {
		Version  string           `json:"version"`
		Settings []stacks.Setting `json:"settings"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	ctx := r.Context()
	end, err := s.changingStack(r.Context(), r.PathValue("name"))
	if err != nil {
		return err
	}
	defer end()
	st, err := s.changeableStack(ctx, r)
	if err != nil {
		return err
	}
	env, err := s.stackEnv(st)
	if err != nil {
		return err
	}
	accepted, err := s.acceptances(st)
	if err != nil {
		return err
	}
	review, err := s.reviewStack(ctx, st.Name, st.Compose, env, accepted)
	if err != nil {
		return badRequest(err.Error())
	}
	current := stacks.UnsafeSettings(review.Findings)
	if req.Version != stackVersion(st.Compose, env) || !stacks.SameSettings(req.Settings, current) {
		return errStackChanged
	}
	if err := review.Refusal(); err != nil {
		return err
	}
	if len(current) == 0 {
		return badRequest("the stack has no unsafe setting to accept")
	}
	// Those already accepted keep who accepted them, and when.
	accepted = stacks.KeepAccepted(review.Findings, accepted)
	now := time.Now().UTC()
	for _, v := range review.Findings {
		if !v.Accepted {
			accepted = append(accepted, stacks.Acceptance{Setting: v.Key(), By: rc.user.Username, At: now})
		}
	}
	sealed, err := s.sealAcceptances(st.Name, accepted)
	if err != nil {
		return err
	}
	if err := s.Store.AcceptStack(ctx, st, sealed); err != nil {
		return err
	}
	st.Acceptances = sealed
	s.audit(r, rc, "stack.accept", st.Name, true, acceptedText(current, s.Stacks.WrittenInFile(ctx, st.Name, []byte(st.Compose))))
	view := s.stackView(ctx, st, env, stacks.NewReview(review.Findings, accepted))
	// Most went off when the setting was saved. It can also have become unsafe
	// since, with what the server has.
	if view.AutomaticOff, err = s.settleAutomatic(ctx, st, store.Unsafe); err != nil {
		return err
	}
	return ok(w, view)
}

// acceptedText lists settings for the audit log, which is neither encrypted nor
// deleted with the stack: only the values the file holds by itself are given.
func acceptedText(settings, writtenInFile []stacks.Setting) string {
	left := map[stacks.Setting]int{}
	for _, s := range writtenInFile {
		left[s]++
	}
	lines := make([]string, 0, len(settings))
	for _, s := range settings {
		value := "(value not in the file)"
		if left[s] > 0 {
			left[s]--
			value = s.Value
		}
		name := s.Setting
		if s.Service != "" {
			name = s.Service + ": " + name
		}
		lines = append(lines, name+" = "+value)
	}
	return strings.Join(lines, "; ")
}
