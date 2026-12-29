package api

import (
	"context"
	"net/http"
	"slices"
	"sync"

	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
)

// Once the Owner accepted a setting of a stack, only the Owner changes it:
// whoever chooses its image, its command or its data holds what was accepted.
// Running it as it is stays open to every Administrator.

const codeStackLocked = "stack_locked"

func locked(st *store.Stack) bool { return st.Acceptances != "" }

// stackLoader reads the stack of a request: storedStack, changeableStack or
// actionableStack.
type stackLoader func(context.Context, *http.Request) (*store.Stack, error)

// stackToChange begins a change of the stack of a request: it waits for its turn
// (changingStack), loads the stack, and refuses a locked one to anyone but the
// Owner. Every handler that edits, renames or deletes a stack starts here, and
// calls the function returned to end the change.
func (s *Server) stackToChange(ctx context.Context, r *http.Request, rc *reqCtx, load stackLoader) (st *store.Stack, end func(), err error) {
	if end, err = s.changingStack(r.Context(), r.PathValue("name")); err != nil {
		return nil, nil, err
	}
	if st, err = load(ctx, r); err == nil {
		err = s.ownerIfLocked(r, rc, st)
	}
	if err != nil {
		end()
		return nil, nil, err
	}
	return st, end, nil
}

// ownerIfLocked refuses a change of a locked stack to anyone but the Owner.
func (s *Server) ownerIfLocked(r *http.Request, rc *reqCtx, st *store.Stack) error {
	if !locked(st) {
		return nil
	}
	return s.ownerOnly(r, rc, st.Name, "the Owner accepted unsafe settings of this stack: only the Owner can edit, rename or delete it")
}

// ownerOfVolumes refuses the removal of the volumes chosen to anyone but the
// Owner, if one belongs to a locked stack.
func (s *Server) ownerOfVolumes(r *http.Request, rc *reqCtx, removed func(stacks.LockedVolume) bool) error {
	vols, err := s.Stacks.LockedVolumes(r.Context())
	if err != nil {
		return dockerErr(err)
	}
	i := slices.IndexFunc(vols, removed)
	if i < 0 {
		return nil
	}
	v := vols[i]
	return s.ownerOnly(r, rc, v.Name, "the volume "+v.Name+" belongs to the stack "+v.Stack+", whose unsafe settings the Owner accepted: only the Owner can delete it")
}

func (s *Server) ownerOnly(r *http.Request, rc *reqCtx, target, why string) error {
	if owner, err := s.allowed(r.Context(), rc.user, Owner); err != nil || owner {
		return err
	}
	return s.refuseToNonOwner(r, rc, codeStackLocked, target, why)
}

// refuseToNonOwner is the refusal, in the audit log too, of what only the Owner
// does with a stack.
func (s *Server) refuseToNonOwner(r *http.Request, rc *reqCtx, code, target, why string) error {
	s.audit(r, rc, code, target, false, r.Method+" "+r.URL.Path)
	return &Error{Status: http.StatusForbidden, Code: code, Message: why}
}

// lockedStacks gives package stacks the locked stacks, whose volumes are the
// Owner's too.
func (s *Server) lockedStacks(ctx context.Context) ([]stacks.LockedStack, error) {
	list, err := s.Store.ListStacks(ctx)
	if err != nil {
		return nil, err
	}
	var out []stacks.LockedStack
	for _, st := range list {
		if !locked(st) {
			continue
		}
		l := stacks.LockedStack{Name: st.Name, Compose: []byte(st.Compose)}
		// What cannot be unsealed must not stop every other stack: this one is
		// then known by what Docker files under its name.
		env, err := s.stackEnv(st)
		if err != nil {
			l.Compose = nil
		}
		l.Env = []byte(env)
		if l.Accepted, err = s.acceptances(st); err != nil {
			l.Compose = nil
		}
		out = append(out, l)
	}
	return out, nil
}

// storedStacks gives package stacks all the stacks.
func (s *Server) storedStacks(ctx context.Context) ([]stacks.StoredStack, error) {
	list, err := s.Store.ListStacks(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]stacks.StoredStack, 0, len(list))
	for _, st := range list {
		out = append(out, s.asStored(st))
	}
	return out, nil
}

// asStored is a stack for package stacks, without its file when its .env cannot
// be unsealed: read without it, the file could say something else.
func (s *Server) asStored(st *store.Stack) stacks.StoredStack {
	out := stacks.StoredStack{Name: st.Name, FormerVolumes: st.FormerVolumes}
	if env, err := s.stackEnv(st); err == nil {
		out.Compose, out.Env = []byte(st.Compose), []byte(env)
	}
	return out
}

// changingStack waits for its turn to change a stack or its containers, then
// refuses while an Update of the stack waits or runs. Every action that changes
// one starts here, before it reads the stack, and keeps its turn until what it
// decided is done: none decides on a stack another one is changing. An Update
// takes the turn to start only: once recorded, it refuses the others by itself.
// A deployment can keep the turn for minutes, while it downloads images. Call
// the function returned to end the change; more than once is fine. No Alert opens
// about what ends in the meantime.
func (s *Server) changingStack(ctx context.Context, stack string) (end func(), err error) {
	if end, err = s.stackChanges.begin(ctx, stack); err != nil {
		return nil, err
	}
	if s.updates != nil {
		var running bool
		if running, err = s.updates.Running(ctx, stack); err == nil && running {
			err = errUpdateRunning
		}
	}
	if err != nil {
		end()
		return nil, err
	}
	release, changed := end, s.services.Changing(stack)
	return func() { changed(); release() }, nil
}

// turns lets one caller at a time in, per name.
type turns struct {
	mu    sync.Mutex
	names map[string]*turn
}

type turn struct {
	busy  chan struct{} // holds one item while a caller is in
	users int           // callers in or waiting
}

func (t *turns) begin(ctx context.Context, name string) (end func(), err error) {
	t.mu.Lock()
	if t.names == nil {
		t.names = map[string]*turn{}
	}
	n := t.names[name]
	if n == nil {
		n = &turn{busy: make(chan struct{}, 1)}
		t.names[name] = n
	}
	n.users++
	t.mu.Unlock()
	leave := func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if n.users--; n.users == 0 {
			delete(t.names, name)
		}
	}
	select {
	case n.busy <- struct{}{}:
		return sync.OnceFunc(func() { <-n.busy; leave() }), nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}
