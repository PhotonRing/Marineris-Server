package api

import (
	"context"
	"net/http"
	"slices"

	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updatecheck"
)

// Which services are updated automatically (docs/adr/0004): any Administrator
// chooses them, only the Owner once the stack has an unsafe setting, accepted or
// waiting. Whoever publishes the image then reaches the server without anyone
// looking.

const codeStackUnsafe = "stack_unsafe"

// safetyOf is what a review says of a stack; one that is locked is Unsafe
// whatever could be checked.
func safetyOf(st *store.Stack, review stacks.Review) store.Safety {
	unsafe, known := review.Unsafe()
	switch {
	case locked(st) || unsafe:
		return store.Unsafe
	case known:
		return store.Safe
	}
	return store.SafetyUnknown
}

// stackSafety is safetyOf for a stack as it is stored.
func (s *Server) stackSafety(ctx context.Context, st *store.Stack) store.Safety {
	if locked(st) {
		return store.Unsafe
	}
	safety, _ := s.judgeStack(ctx, st)
	return safety
}

// judgeStack is what the policy makes of a stack as it is stored; the state is ""
// when it could not be fully checked.
func (s *Server) judgeStack(ctx context.Context, st *store.Stack) (store.Safety, stacks.State) {
	review, err := s.reviewStored(ctx, st)
	switch {
	case err != nil && locked(st):
		return store.Unsafe, ""
	case err != nil:
		return store.SafetyUnknown, ""
	}
	policy := review.Policy
	if slices.ContainsFunc(review.Findings, func(v stacks.Violation) bool { return v.Partial }) {
		policy = ""
	}
	return safetyOf(st, review), policy
}

// reviewStored is reviewStack for a stack as it is stored.
func (s *Server) reviewStored(ctx context.Context, st *store.Stack) (stacks.Review, error) {
	if err := s.requireStacks(); err != nil {
		return stacks.Review{}, err
	}
	env, err := s.stackEnv(st)
	if err != nil {
		return stacks.Review{}, err
	}
	accepted, err := s.acceptances(st)
	if err != nil {
		return stacks.Review{}, err
	}
	return s.reviewStack(ctx, st.Name, st.Compose, env, accepted)
}

// Why the Automatic updates skip a stack whose services were chosen, besides
// codeOldCompose.
const (
	skippedCheckOff   = "check_off"
	skippedNotChecked = "not_checked"
	skippedRefused    = "refused"
	skippedWaits      = "waits_for_owner"
	skippedNotApplied = "changes_not_applied"
)

// automaticSkipped is why the Automatic updates skip a stack, "" when they do
// not. It is worked out when it is read, and goes with its reason;
// updateStackAutomatically refuses the same by itself.
func automaticSkipped(rc *reqCtx, sum *stackSummary, safety store.Safety, policy stacks.State) string {
	switch {
	case !rc.settings.UpdateCheckEnabled:
		return skippedCheckOff
	case safety == store.SafetyUnknown, policy == "":
		return skippedNotChecked
	case policy == stacks.StateRefused:
		return skippedRefused
	case policy == stacks.StateWaiting:
		return skippedWaits
	case sum.PendingChanges:
		return skippedNotApplied
	}
	return sum.UpdateProblem
}

// serviceNames are the services of a file, nil when it cannot be read.
func serviceNames(compose string) []string {
	defs, err := stacks.Services([]byte(compose))
	if err != nil {
		return nil
	}
	out := []string{}
	for _, d := range defs {
		out = append(out, d.Name)
	}
	return out
}

// settleAutomatic turns off the choices that no longer hold for a stack, and
// returns those its unsafe settings ended. The caller has the stack's turn.
func (s *Server) settleAutomatic(ctx context.Context, st *store.Stack, safety store.Safety) ([]string, error) {
	off, err := s.Store.SettleAutomatic(ctx, st.Name, serviceNames(st.Compose), safety)
	if err != nil {
		return nil, err
	}
	s.auditAutomaticOff(ctx, st.Name, off)
	return off.Unsafe, nil
}

const auditAutomatic = "stack.service.automatic"

func (s *Server) auditAutomaticOff(ctx context.Context, stack string, off store.AutomaticOff) {
	write := func(services []string, why string) {
		for _, name := range services {
			if err := s.Store.Audit(context.WithoutCancel(ctx), store.AuditEntry{Actor: store.ActorMarineris, Action: auditAutomatic,
				Target: stack + "/" + name, Success: true, Details: "off: " + why}); err != nil {
				s.Log.Error("audit write failed", "err", err)
			}
		}
	}
	write(off.Unsafe, "the stack has an unsafe setting")
	write(off.Gone, "the stack no longer has this service")
}

// mayChooseAutomatic tells whether an Administrator may change the choices of a
// stack. One that could not be checked may have an unsafe setting.
func (s *Server) mayChooseAutomatic(ctx context.Context, u *store.User, safety store.Safety) (bool, error) {
	if safety == store.Safe {
		return true, nil
	}
	return s.allowed(ctx, u, Owner)
}

// showAutomatic adds the choices to the answer about the services of a stack, and
// why they are not followed. It comes after what these reasons are read from.
func (s *Server) showAutomatic(ctx context.Context, rc *reqCtx, st *store.Stack, sum *stackSummary) error {
	safety, policy := s.judgeStack(ctx, st)
	chosen, err := s.Store.AutomaticServices(ctx, st.Name, safety)
	if err != nil {
		return err
	}
	pinned := s.pinnedServices(ctx, st)
	for i := range sum.Services {
		v := &sum.Services[i]
		v.Pinned = slices.Contains(pinned, v.Name)
		v.Automatic = chosen[v.Name] && !v.Pinned
		if v.Automatic && sum.State != stateNotDeployed {
			sum.AutomaticSkipped = automaticSkipped(rc, sum, safety, policy)
		}
	}
	sum.MayChooseAutomatic, err = s.mayChooseAutomatic(ctx, rc.user, safety)
	return err
}

// pinnedServices are those that never have an Update.
func (s *Server) pinnedServices(ctx context.Context, st *store.Stack) (out []string) {
	if s.Stacks == nil {
		return nil
	}
	for _, i := range s.storedImages(ctx, st) {
		if updatecheck.IsPinned(i) {
			out = append(out, i.Service)
		}
	}
	return out
}

// handleServiceAutomatic chooses whether a service is updated automatically.
func (s *Server) handleServiceAutomatic(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	var req struct {
		Automatic *bool `json:"automatic"`
	}
	if err := decode(r, &req); err != nil {
		return err
	}
	if req.Automatic == nil {
		return fieldError("automatic", "must be true or false")
	}
	on := *req.Automatic
	ctx := r.Context()
	// Its turn: the stack does not become unsafe between the check and the choice.
	end, err := s.changingStack(ctx, r.PathValue("name"))
	if err != nil {
		return err
	}
	defer end()
	st, svc, err := s.lookupService(ctx, r, s.changeableStack)
	if err != nil {
		return err
	}
	safety := s.stackSafety(ctx, st)
	if may, err := s.mayChooseAutomatic(ctx, rc.user, safety); err != nil {
		return err
	} else if !may {
		why := "this stack has an unsafe setting: only the Owner chooses which of its services are updated automatically"
		if safety == store.SafetyUnknown {
			why = "this stack could not be fully checked and may have an unsafe setting: only the Owner chooses which of its services are updated automatically"
		}
		return s.refuseToNonOwner(r, rc, codeStackUnsafe, st.Name+"/"+svc, why)
	}
	if on && slices.Contains(s.pinnedServices(ctx, st), svc) {
		return &Error{Status: http.StatusConflict, Code: "pinned", Message: "the file names this image by its digest, or says never to download it (pull_policy: never): it never has an update"}
	}
	if _, err := s.settleAutomatic(ctx, st, safety); err != nil {
		return err
	}
	changed, err := s.Store.SetAutomatic(ctx, st.Name, svc, on, safety)
	if err != nil {
		return err
	}
	if changed {
		details := "off"
		if on {
			details = "on"
		}
		s.audit(r, rc, auditAutomatic, st.Name+"/"+svc, true, details)
	}
	return ok(w, map[string]bool{"automatic": on})
}
