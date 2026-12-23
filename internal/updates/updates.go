// Package updates makes the Updates of stacks: it downloads the images of
// services, replaces their containers, watches the new ones and, when one does
// not start properly, brings the Previous images back (docs/adr/0008). It also
// returns a service to its Previous image by hand, later: an operation like an
// Update (return.go).
//
// An Update goes on in the background: Start records it and returns, State says
// where it is or how it ended. The server makes one at a time, whatever the
// stack, because stacks share the names of images; the others wait their turn.
package updates

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/updatecheck"
)

// Steps of a running Update. It goes back from watching to starting for the
// services that depend on those it has just watched.
const (
	StepWaiting     = "waiting" // for the Update of another stack
	StepDownloading = "downloading"
	StepStarting    = "starting"
	StepWatching    = "watching"
	StepReturning   = "returning"
)

// Outcomes of an Update. A return by hand ends as Returned or ReturnFailed.
const (
	Updated        = "updated"
	UpToDate       = "up_to_date"      // there was nothing newer
	DownloadFailed = "download_failed" // nothing was replaced
	Returned       = "returned"        // it failed, and the Previous images run
	ReturnFailed   = "return_failed"   // it failed, and so did they
)

// States of a service before an Update.
const (
	WasRunning = "running"
	WasFailing = "failing" // unhealthy, or restarting again and again
	WasStopped = "stopped"
	WasDone    = "done" // a one-shot task that ended with code 0
)

const (
	// downloadLimit and replaceLimit only end what would never end.
	downloadLimit = 2 * time.Hour
	replaceLimit  = 30 * time.Minute
)

// Docker is what an Update asks Docker.
type Docker interface {
	List(ctx context.Context) ([]docker.Container, error)
	Inspect(ctx context.Context, ref string) (*docker.Detail, error)
	ImageID(ctx context.Context, name string) (string, error)
	TagImage(ctx context.Context, id, name string) error
	ImageDigests(ctx context.Context, ref string) (docker.ImageDigests, error)
	// ImageNames and ImagesInUse tell what still has an image.
	ImageNames(ctx context.Context, id string) ([]string, error)
	ImagesInUse(ctx context.Context) (map[string]bool, error)
	DeleteImage(ctx context.Context, id string) error
	// MayChangeImages tells whether images may be tagged and deleted.
	MayChangeImages(ctx context.Context) (bool, error)
}

// Stacks is what an Update asks the stack manager.
type Stacks interface {
	CheckName(ctx context.Context, name string) error
	Check(ctx context.Context, name string, composeYAML, env []byte) ([]stacks.Violation, error)
	Images(ctx context.Context, name string, composeYAML, env []byte) []stacks.ServiceImage
	DownloadImages(ctx context.Context, d stacks.Definition, services []string) error
	ReplaceContainers(ctx context.Context, d stacks.Definition, services []string) error
	ReplaceStoppedContainers(ctx context.Context, d stacks.Definition, services []string) error
}

// Clock is the time an Update waits by.
type Clock interface {
	Now() time.Time
	// Sleep returns early, with its error, when the context ends.
	Sleep(ctx context.Context, d time.Duration) error
}

// Deps are what the Updates need.
type Deps struct {
	Store  *store.Store
	Docker Docker
	Stacks Stacks
	// Definition reads a stack as it is stored.
	Definition func(ctx context.Context, stack string) (stacks.Definition, error)
	Checks     Checks
	// Attach puts new containers of a stack back on the apps network: those
	// named, which were on it, and those that a route leads to.
	Attach func(ctx context.Context, stack string, containers []string)
	Clock  Clock // the system's when nil
	Log    *slog.Logger
}

// Checks asks the registries (updatecheck.Checker).
type Checks interface {
	AskAbout(ctx context.Context, st *store.Stack, services []string) (map[string]updatecheck.State, error)
	Downloads(ctx context.Context, images []string) (done func(context.Context))
}

// Manager makes the Updates.
type Manager struct {
	Deps
	// life ends when Marineris stops.
	life context.Context
	end  context.CancelFunc
	runs sync.WaitGroup
	// mayChangeImages is the last answer to CheckCompose.
	mayChangeImages atomic.Bool

	// replacing is held while containers are replaced (replace).
	replacing sync.Mutex

	mu sync.Mutex
	// last is closed when the last Update of the queue is over.
	last chan struct{}
}

// New returns a Manager.
func New(d Deps) *Manager {
	if d.Clock == nil {
		d.Clock = systemClock{}
	}
	m := &Manager{Deps: d, last: make(chan struct{})}
	close(m.last)
	m.life, m.end = context.WithCancel(context.Background())
	return m
}

// Wait blocks until every Update is over.
func (m *Manager) Wait() { m.runs.Wait() }

// WaitForTurn blocks until the Updates asked for so far are over. It fails when
// Marineris stops first, or ctx ends.
func (m *Manager) WaitForTurn(ctx context.Context) error {
	m.mu.Lock()
	last := m.last
	m.mu.Unlock()
	select {
	case <-last:
		return m.life.Err()
	case <-ctx.Done():
		return ctx.Err()
	case <-m.life.Done():
		return m.life.Err()
	}
}

// Busy tells whether an Update waits or runs, whatever the stack.
func (m *Manager) Busy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.free()
}

// free tells whether an Update would begin at once. The caller holds mu.
func (m *Manager) free() bool {
	select {
	case <-m.last:
		return true
	default:
		return false
	}
}

// Stop interrupts the Updates, because Marineris stops, and waits for them.
// They stay recorded as they were: running, at their last step.
func (m *Manager) Stop() {
	m.end()
	m.runs.Wait()
}

// Request is an Update to make.
type Request struct {
	Stack string
	// Services are those to update; every one that has a container when empty.
	Services []string
	// Actor is who asks for it.
	Actor string
	// Automatic: nobody looks. It never waits (ErrBusy), and gives a service only
	// an image that its registry announces and that it has not left.
	Automatic bool
}

// State returns the Update of a stack that runs, or the last one; nil when it
// never had one.
func (m *Manager) State(ctx context.Context, stack string) (*store.Update, error) {
	u, err := m.Store.GetUpdate(ctx, stack)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return u, err
}

// Running tells whether an Update of a stack waits or runs.
func (m *Manager) Running(ctx context.Context, stack string) (bool, error) {
	u, err := m.State(ctx, stack)
	return u != nil && u.Outcome == "", err
}

// Start begins an Update and returns it as it is recorded. What refuses it is
// answered here (ready); what happens later is in State. The caller has the
// stack's turn: nothing changes the stack until the Update is recorded, and it
// is refused from then on.
func (m *Manager) Start(ctx context.Context, r Request) (*store.Update, error) {
	if err := m.life.Err(); err != nil {
		return nil, err
	}
	def, containers, err := m.ready(ctx, r.Stack, r.Services)
	if err != nil {
		return nil, err
	}
	op := m.operation(ctx, def, &store.Update{Stack: r.Stack, Actor: r.Actor, Automatic: r.Automatic})
	if op.Services, err = m.before(ctx, op, containers, r.Services); err != nil {
		return nil, err
	}
	return m.enqueue(ctx, op)
}

// enqueue records an Update and makes it once those before it are over.
func (m *Manager) enqueue(ctx context.Context, op *operation) (*store.Update, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case !m.free() && op.Automatic:
		return nil, ErrBusy
	case !m.free():
		op.Step = StepWaiting
	case op.Return:
		op.Step = StepReturning
	default:
		op.Step = StepDownloading
	}
	if err := m.Store.BeginUpdate(ctx, op.Update); err != nil {
		return nil, err
	}
	begun := *op.Update // the Update changes it from now on
	begun.Services = slices.Clone(op.Services)
	m.queue(func(ctx context.Context) { m.run(ctx, op, m.update) })
	return &begun, nil
}

// queue does a work once those before it are over. The caller holds mu.
func (m *Manager) queue(work func(context.Context)) {
	before, over := m.last, make(chan struct{})
	m.last = over
	m.runs.Go(func() {
		defer close(over)
		select {
		case <-before:
			work(m.life)
		case <-m.life.Done(): // what it is about stays recorded as it is
		}
	})
}

// run makes an Update, or what is left of it, and records how it ended.
func (m *Manager) run(ctx context.Context, op *operation, how func(context.Context, *operation) (outcome string)) {
	outcome := how(ctx, op)
	if ctx.Err() != nil {
		return // Marineris stops: nothing failed, and the record says where it was
	}
	// A service that did not work before is no failure, returned or not.
	if outcome == ReturnFailed || outcome == Returned && len(op.StillFailing) > 0 {
		if m.findStayed(ctx, op); ctx.Err() != nil {
			return
		}
	}
	op.Step, op.Outcome = "", outcome
	var after map[string]store.ServiceImages
	before, err := m.Store.ServiceImages(ctx, op.Stack)
	if err == nil {
		after = m.remembered(ctx, op.Update, before)
		err = m.Store.EndUpdate(ctx, op.Update, after)
	}
	if err != nil {
		m.Log.Error("recording the result of an update failed", "stack", op.Stack, "outcome", outcome, "err", err)
		return
	}
	m.Log.Info("update ended", "stack", op.Stack, "outcome", outcome)
	m.auditEnd(ctx, op.Update)
	m.clean(ctx, replacedBy(op.Update, before, after))
}

// remembered is what an operation that is over leaves to remember of the images
// of its services; before is what was remembered until then.
func (m *Manager) remembered(ctx context.Context, u *store.Update, before map[string]store.ServiceImages) map[string]store.ServiceImages {
	if u.Outcome == UpToDate || u.Outcome == DownloadFailed {
		return nil
	}
	// Returned only because Marineris restarted, an image was never judged.
	judged := u.Failure == nil || u.Failure.Reason != cutShort
	out := map[string]store.ServiceImages{}
	for _, s := range u.Services {
		was := before[s.Name]
		switch {
		case s.New == "" || !judged && !s.Stayed:
		case u.Outcome == Updated:
			out[s.Name] = store.ServiceImages{Previous: &store.PreviousImage{Name: s.Image, ID: s.Ran}}
		case !u.Return:
			if s.Stayed && m.onServer(ctx, s.Ran) { // it can still return, by hand
				was.Previous = &store.PreviousImage{Name: s.Image, ID: s.Ran}
			}
			if judged {
				// Also a service whose turn had not come: these images do not go together.
				was.Left = refusedToo(m.left(ctx, s, store.LeftByFailure), was.Left)
			}
			out[s.Name] = was
		case s.Replaced: // otherwise the return failed before it changed anything
			if !s.Stayed {
				was.Previous = nil
			}
			was.Left = refusedToo(m.left(ctx, s, store.LeftByHand), was.Left)
			out[s.Name] = was
		}
	}
	return out
}

// left describes the newer image a service no longer runs.
func (m *Manager) left(ctx context.Context, s store.UpdateService, why string) *store.LeftImage {
	d, err := m.Docker.ImageDigests(ctx, s.New)
	if err != nil {
		m.Log.Warn("reading the digests of an image that was left failed", "service", s.Name, "image", s.New, "err", err)
	}
	return &store.LeftImage{Name: s.Image, Digests: updatecheck.Digests(s.New, d), Why: why}
}

// update makes an Update from its step, which is waiting, downloading or, once
// Marineris has restarted, returning.
func (m *Manager) update(ctx context.Context, op *operation) (outcome string) {
	if op.Return {
		return m.returnByHand(ctx, op)
	}
	if op.Step == StepReturning {
		return m.bringBackAll(ctx, op)
	}
	if op.Step == StepWaiting {
		// The Updates before this one may have moved its tags, and its containers
		// lived on.
		if op.Failure = m.describeAgain(ctx, op); op.Failure != nil {
			return DownloadFailed
		}
		m.step(ctx, op.Update, StepDownloading)
	}
	if op.Failure = m.download(ctx, op); op.Failure != nil {
		if ctx.Err() == nil {
			op.ReturnFailure = m.putTagsBack(ctx, op)
		}
		return DownloadFailed
	}
	if !slices.ContainsFunc(op.Services, func(s store.UpdateService) bool { return s.New != "" }) {
		return UpToDate
	}
	if op.Failure = m.replaceAll(ctx, op); op.Failure == nil {
		return Updated
	}
	return m.giveUp(ctx, op)
}

// giveUp returns the services of an Update that failed.
func (m *Manager) giveUp(ctx context.Context, op *operation) (outcome string) {
	if ctx.Err() != nil {
		return ""
	}
	for i := range op.Services {
		op.Services[i].Made = false
	}
	m.step(ctx, op.Update, StepReturning)
	return m.bringBackAll(ctx, op)
}

// bringBackAll is bringBack, and how the operation then ended.
func (m *Manager) bringBackAll(ctx context.Context, op *operation) (outcome string) {
	if op.ReturnFailure = m.bringBack(ctx, op); op.ReturnFailure != nil {
		return ReturnFailed
	}
	return Returned
}

// step records where an Update is.
func (m *Manager) step(ctx context.Context, u *store.Update, step string) {
	u.Step = step
	if err := m.Store.SaveUpdate(ctx, u); err != nil && ctx.Err() == nil {
		m.Log.Error("recording the step of an update failed", "stack", u.Stack, "step", step, "err", err)
	}
}

func names(services []store.UpdateService) []string {
	var out []string
	for _, s := range services {
		out = append(out, s.Name)
	}
	return out
}

// failure is that of an operation on services: about the one, or about all.
func failure(services []string, reason string) *store.UpdateFailure {
	f := &store.UpdateFailure{Reason: reason}
	if len(services) == 1 {
		f.Service = services[0]
	}
	return f
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
