// Package updates makes the Updates of stacks: it downloads the images of
// services, replaces their containers, watches the new ones and, when one does
// not start properly, brings the Previous images back (docs/adr/0008).
//
// An Update goes on in the background: Start records it and returns, State says
// where it is or how it ended.
package updates

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
)

// Steps of a running Update.
const (
	StepDownloading = "downloading"
	StepStarting    = "starting"
	StepWatching    = "watching"
	StepReturning   = "returning"
)

// Outcomes of an Update.
const (
	Updated        = "updated"
	UpToDate       = "up_to_date"      // the download brought nothing newer
	DownloadFailed = "download_failed" // nothing was replaced
	Returned       = "returned"        // it failed, and the Previous images run
	ReturnFailed   = "return_failed"   // it failed, and so did they
)

// States of a service before an Update.
const (
	WasRunning = "running"
	WasFailing = "failing" // unhealthy, or restarting again and again
	WasStopped = "stopped"
)

const (
	// downloadLimit and replaceLimit only end what would never end.
	downloadLimit = 2 * time.Hour
	replaceLimit  = 30 * time.Minute
)

// ErrNotDeployed is returned for a service without a container.
var ErrNotDeployed = errors.New("updates: the service has no container")

// Docker is what an Update asks Docker.
type Docker interface {
	List(ctx context.Context) ([]docker.Container, error)
	Inspect(ctx context.Context, ref string) (*docker.Detail, error)
	ImageID(ctx context.Context, name string) (string, error)
	TagImage(ctx context.Context, id, name string) error
}

// Stacks is what an Update asks the stack manager.
type Stacks interface {
	Check(ctx context.Context, name string, composeYAML, env []byte) ([]stacks.Violation, error)
	Images(ctx context.Context, name string, composeYAML, env []byte) []stacks.ServiceImage
	DownloadImages(ctx context.Context, d stacks.Definition, services []string) error
	ReplaceContainers(ctx context.Context, d stacks.Definition, services []string) error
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
	// Downloads is called with the names of images before their download, and
	// what it returns after (updatecheck.Checker.Downloads).
	Downloads func(ctx context.Context, images []string) (done func(context.Context))
	Clock     Clock // the system's when nil
	Log       *slog.Logger
}

// Manager makes the Updates.
type Manager struct {
	Deps
	// life ends when Marineris stops.
	life context.Context
	end  context.CancelFunc
	runs sync.WaitGroup
}

// New returns a Manager.
func New(d Deps) *Manager {
	if d.Clock == nil {
		d.Clock = systemClock{}
	}
	m := &Manager{Deps: d}
	m.life, m.end = context.WithCancel(context.Background())
	return m
}

// Wait blocks until every Update is over.
func (m *Manager) Wait() { m.runs.Wait() }

// Stop interrupts the Updates, because Marineris stops, and waits for them.
// They stay recorded as they were: running, at their last step.
func (m *Manager) Stop() {
	m.end()
	m.runs.Wait()
}

// Request is an Update to make.
type Request struct {
	Stack    string
	Services []string
	// Actor is who asks for it.
	Actor string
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

// Start begins an Update and returns it as it is recorded. What refuses it is
// answered here; what happens later is in State.
func (m *Manager) Start(ctx context.Context, r Request) (*store.Update, error) {
	if err := m.life.Err(); err != nil {
		return nil, err
	}
	def, err := m.Definition(ctx, r.Stack)
	if err != nil {
		return nil, err
	}
	findings, err := m.Stacks.Check(ctx, def.Name, def.Compose, def.Env)
	if err != nil {
		return nil, err
	}
	if err := stacks.NewReview(findings, def.Accepted).Err(); err != nil {
		return nil, err
	}
	u := &store.Update{Stack: r.Stack, Actor: r.Actor, Step: StepDownloading}
	if u.Services, err = m.before(ctx, def, r.Services); err != nil {
		return nil, err
	}
	if err := m.Store.BeginUpdate(ctx, u); err != nil {
		return nil, err
	}
	begun := *u // the Update changes it from now on
	begun.Services = slices.Clone(u.Services)
	m.runs.Go(func() { m.run(m.life, def, u) })
	return &begun, nil
}

// before describes services as they are now.
func (m *Manager) before(ctx context.Context, def stacks.Definition, names []string) ([]store.UpdateService, error) {
	containers, err := m.Docker.List(ctx)
	if err != nil {
		return nil, err
	}
	images := map[string]string{}
	for _, i := range m.Stacks.Images(ctx, def.Name, def.Compose, def.Env) {
		images[i.Service] = i.Image
	}
	var out []store.UpdateService
	for _, name := range names {
		own := containersOf(containers, def.Name, name)
		if len(own) == 0 {
			return nil, fmt.Errorf("%w: %s", ErrNotDeployed, name)
		}
		s := store.UpdateService{Name: name, Image: images[name], Ran: own[0].ImageID, State: stateOf(own)}
		if s.Tagged, err = m.Docker.ImageID(ctx, s.Image); err != nil && !errors.Is(err, docker.ErrNoImage) {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func containersOf(all []docker.Container, stack, service string) []docker.Container {
	return slices.DeleteFunc(slices.Clone(all), func(c docker.Container) bool { return c.Stack != stack || c.Service != service })
}

func stateOf(own []docker.Container) string {
	state := WasStopped
	for _, c := range own {
		switch {
		case c.Health == "unhealthy" && c.State == "running", c.State == "restarting":
			return WasFailing
		case c.State == "running":
			state = WasRunning
		}
	}
	return state
}

// run makes an Update and records how it ended.
func (m *Manager) run(ctx context.Context, def stacks.Definition, u *store.Update) {
	outcome := m.update(ctx, def, u)
	if ctx.Err() != nil {
		return // Marineris stops: nothing failed, and the record says where it was
	}
	previous := map[string]store.PreviousImage{}
	if outcome == Updated {
		for _, s := range u.Services {
			if s.Replaced {
				previous[s.Name] = store.PreviousImage{Name: s.Image, ID: s.Ran}
			}
		}
	}
	u.Step, u.Outcome = "", outcome
	if err := m.Store.EndUpdate(ctx, u, previous); err != nil {
		m.Log.Error("recording the result of an update failed", "stack", u.Stack, "outcome", outcome, "err", err)
		return
	}
	m.Log.Info("update ended", "stack", u.Stack, "outcome", outcome)
}

func (m *Manager) update(ctx context.Context, def stacks.Definition, u *store.Update) (outcome string) {
	if u.Failure = m.download(ctx, def, u); u.Failure != nil {
		if ctx.Err() == nil {
			u.ReturnFailure = m.putTagsBack(ctx, u)
		}
		return DownloadFailed
	}
	services := replaced(u)
	if len(services) == 0 {
		return UpToDate
	}
	m.step(ctx, u, StepStarting)
	if u.Failure = m.replaceAndWatch(ctx, def, u, services); u.Failure == nil {
		return Updated
	}
	if ctx.Err() != nil {
		return ""
	}
	m.step(ctx, u, StepReturning)
	if u.ReturnFailure = m.bringBack(ctx, def, u, services); u.ReturnFailure != nil {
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

func names(u *store.Update) []string {
	var out []string
	for _, s := range u.Services {
		out = append(out, s.Name)
	}
	return out
}

func replaced(u *store.Update) []string {
	var out []string
	for _, s := range u.Services {
		if s.Replaced {
			out = append(out, s.Name)
		}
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

// download downloads the images, then marks the services to replace: those
// whose containers do not all run the image their name now points to.
func (m *Manager) download(ctx context.Context, def stacks.Definition, u *store.Update) *store.UpdateFailure {
	limited, cancel := context.WithTimeout(ctx, downloadLimit)
	defer cancel()
	var images []string
	for _, s := range u.Services {
		images = append(images, s.Image)
	}
	downloaded := m.Downloads(limited, images)
	err := m.Stacks.DownloadImages(limited, def, names(u))
	downloaded(limited)
	if err != nil {
		return failure(names(u), err.Error())
	}
	containers, err := m.Docker.List(limited)
	if err != nil {
		return failure(names(u), err.Error())
	}
	for i := range u.Services {
		s := &u.Services[i]
		id, err := m.Docker.ImageID(limited, s.Image)
		if err != nil {
			return failure([]string{s.Name}, err.Error())
		}
		s.Replaced = slices.ContainsFunc(containersOf(containers, def.Name, s.Name), func(c docker.Container) bool { return c.ImageID != id })
	}
	return nil
}

// putTagsBack undoes a download: each name points again to the image it pointed
// to before.
func (m *Manager) putTagsBack(ctx context.Context, u *store.Update) *store.UpdateFailure {
	for _, s := range u.Services {
		if s.Tagged == "" {
			continue // there is nothing to point it to
		}
		if id, err := m.Docker.ImageID(ctx, s.Image); err == nil && id == s.Tagged {
			continue
		}
		if err := m.Docker.TagImage(ctx, s.Tagged, s.Image); err != nil {
			return failure([]string{s.Name}, err.Error())
		}
	}
	return nil
}

// replaceAndWatch gives services new containers, and says why one of them does
// not start properly.
func (m *Manager) replaceAndWatch(ctx context.Context, def stacks.Definition, u *store.Update, services []string) *store.UpdateFailure {
	limited, cancel := context.WithTimeout(ctx, replaceLimit)
	defer cancel()
	if err := m.Stacks.ReplaceContainers(limited, def, services); err != nil {
		return failure(services, err.Error())
	}
	if u.Step == StepStarting { // a return is one step, its watch included
		m.step(ctx, u, StepWatching)
	}
	return m.watch(ctx, def.Name, services)
}

// bringBack returns services to the images they ran before: their names point
// to them again, so that a later recreation does not start what failed.
func (m *Manager) bringBack(ctx context.Context, def stacks.Definition, u *store.Update, services []string) *store.UpdateFailure {
	for _, s := range u.Services {
		if !s.Replaced {
			continue
		}
		if err := m.Docker.TagImage(ctx, s.Ran, s.Image); err != nil {
			return failure([]string{s.Name}, err.Error())
		}
	}
	return m.replaceAndWatch(ctx, def, u, services)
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
