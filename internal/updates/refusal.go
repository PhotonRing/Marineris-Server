package updates

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
)

var (
	// ErrNotDeployed is returned for a stack, or a service, without a container.
	ErrNotDeployed = errors.New("updates: no container")
	// ErrNotApplied is returned for a stack whose stored file is not the one its
	// containers were made from: an Update would apply it.
	ErrNotApplied = errors.New("updates: the stored file has not been applied")
	// ErrBusy is returned for an Automatic update while another Update waits or
	// runs: what decides on it is then to be read again.
	ErrBusy = errors.New("updates: another update waits or runs")
	// ErrNoPreviousImage is returned for the return of a service that has no
	// Previous image, or runs it already.
	ErrNoPreviousImage = errors.New("updates: the service has no Previous image to return to")
	// ErrPreviousImageGone is returned when the server no longer has it.
	ErrPreviousImageGone = errors.New("updates: the Previous image is no longer on the server")
)

// Refusal is why services of a stack cannot be updated, or returned to their
// Previous images, now; nil when they can. Without services it is about the
// stack alone. The reason is store.ErrUpdateRunning, ErrNotDeployed,
// ErrNotApplied, ErrOldCompose, a stacks.PolicyError, stacks.ErrOwnProject or
// ErrOwnProjectUnknown; any other error means that it could not be told.
//
// It holds for as long as the caller has the stack's turn.
func (m *Manager) Refusal(ctx context.Context, stack string, services []string) error {
	_, _, err := m.ready(ctx, stack, services)
	return err
}

// ready reads a stack and the containers of the server, and refuses what
// Refusal tells. Every operation starts here: a new reason goes here too.
func (m *Manager) ready(ctx context.Context, stack string, services []string) (def stacks.Definition, containers []docker.Container, err error) {
	refuse := func(err error) (stacks.Definition, []docker.Container, error) { return stacks.Definition{}, nil, err }
	st, err := m.Store.GetStack(ctx, stack)
	if err != nil {
		return refuse(err)
	}
	if running, err := m.Running(ctx, stack); err != nil {
		return refuse(err)
	} else if running {
		return refuse(store.ErrUpdateRunning)
	}
	if err := m.Stacks.CheckName(ctx, stack); err != nil {
		return refuse(err)
	}
	// Before what "Apply changes" would solve: it is refused for this too.
	if def, err = m.Definition(ctx, stack); err != nil {
		return refuse(err)
	}
	findings, err := m.Stacks.Check(ctx, def.Name, def.Compose, def.Env)
	if err != nil {
		return refuse(err)
	}
	if err := stacks.NewReview(findings, def.Accepted).Err(); err != nil {
		return refuse(err)
	}
	if containers, err = m.Docker.List(ctx); err != nil {
		return refuse(err)
	}
	if !slices.ContainsFunc(containers, func(c docker.Container) bool { return c.Stack == stack }) {
		return refuse(fmt.Errorf("%w: %s", ErrNotDeployed, stack))
	}
	if st.PendingChanges(true) {
		return refuse(ErrNotApplied)
	}
	for _, name := range services {
		if len(containersOf(containers, stack, name)) == 0 {
			return refuse(fmt.Errorf("%w: %s/%s", ErrNotDeployed, stack, name))
		}
	}
	// The last: it asks Docker about an image that does not exist.
	if err := m.CheckCompose(ctx); err != nil {
		return refuse(err)
	}
	return def, containers, nil
}
