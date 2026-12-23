// Package updatecheck says which services of the stacks have an Update
// available: it asks the registries for the digest each image name leads to
// now, remembers their answers, and compares them with what the containers run.
//
// Start checks every deployed stack, in the background; Ask asks for some
// images at once; States reads. The answers are kept by image name and compared
// when they are read: the state of a service follows its containers.
package updatecheck

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/registry"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
)

// askers is how many registries are asked at the same time.
const askers = 4

// Docker is what the check asks Docker.
type Docker interface {
	List(ctx context.Context) ([]docker.Container, error)
	// ImageDigests are the digests of an image of the server, by its ID or a name
	// (docker.ErrNoImage without one).
	ImageDigests(ctx context.Context, ref string) (docker.ImageDigests, error)
}

// Registry gives the digest an image name leads to now, or a *registry.Error.
type Registry interface {
	Digest(ctx context.Context, name string) (string, error)
}

// Deps are what a Checker needs.
type Deps struct {
	Store    *store.Store
	Docker   Docker
	Registry Registry
	// Images reads the images of a stack as it is stored: none when its file
	// cannot be read.
	Images func(ctx context.Context, st *store.Stack) []stacks.ServiceImage
	Log    *slog.Logger
}

// Checker checks the images of the stacks.
type Checker struct {
	Deps
	// life ends when Marineris stops.
	life context.Context
	end  context.CancelFunc
	runs sync.WaitGroup

	mu sync.Mutex
	// running is the check that runs; nil without one.
	running *run
}

// run is one check. err is read once done is closed.
type run struct {
	done chan struct{}
	err  error
}

// New returns a Checker.
func New(d Deps) *Checker {
	c := &Checker{Deps: d}
	c.life, c.end = context.WithCancel(context.Background())
	return c
}

// Start begins a check of every deployed stack, or joins the one that runs. The
// channel is closed once it is over.
func (c *Checker) Start() <-chan struct{} { return c.start().done }

// Check is Start, and waits for the end.
func (c *Checker) Check() error {
	r := c.start()
	<-r.done
	return r.err
}

func (c *Checker) start() *run {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running != nil {
		return c.running
	}
	r := &run{done: make(chan struct{})}
	if r.err = c.life.Err(); r.err != nil {
		close(r.done)
		return r
	}
	c.running = r
	c.runs.Go(func() {
		r.err = c.check(c.life)
		if r.err != nil && c.life.Err() == nil {
			c.Log.Error("checking the images of the stacks failed", "err", r.err)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.running = nil
		close(r.done)
	})
	return r
}

// Running tells whether a check runs.
func (c *Checker) Running() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running != nil
}

// Wait blocks until no check runs.
func (c *Checker) Wait() { c.runs.Wait() }

// Stop interrupts the check, because Marineris stops, and waits for it. The
// answers it already has are kept.
func (c *Checker) Stop() {
	c.mu.Lock()
	c.end()
	c.mu.Unlock()
	c.runs.Wait()
}

func (c *Checker) check(ctx context.Context) error {
	list, err := c.Store.ListStacks(ctx)
	if err != nil {
		return err
	}
	containers, err := c.Docker.List(ctx)
	if err != nil {
		return err
	}
	own := byService(containers)
	var asked, known []string
	for _, st := range list {
		for _, i := range c.Images(ctx, st) {
			known = append(known, i.Image)
			if len(own[service{st.Name, i.Service}]) > 0 && !neverDownloaded(i) {
				asked = append(asked, i.Image)
			}
		}
	}
	if err := c.Ask(ctx, asked); err != nil {
		return err
	}
	// What no stack names any more is forgotten.
	return c.Store.EndImageCheck(ctx, slices.Collect(maps.Keys(followed(known))))
}

// followed are the images that can change under their name, by the key their
// answer is kept under. The others need no answer.
func followed(names []string) map[string]registry.Image {
	out := map[string]registry.Image{}
	for _, name := range names {
		if img, err := registry.ParseName(name); err == nil && img.Digest == "" {
			out[img.String()] = img
		}
	}
	return out
}

func neverDownloaded(i stacks.ServiceImage) bool { return i.PullPolicy == "never" }

// IsPinned tells whether a service never has an Update: its file asks for an
// exact image, or for none to be downloaded.
func IsPinned(i stacks.ServiceImage) bool {
	img, _ := registry.ParseName(i.Image)
	return img.Digest != "" || neverDownloaded(i)
}

// Ask asks the registries for the images of these names, each once, and keeps
// their answers. A registry that gives none is no error: its reason is kept.
func (c *Checker) Ask(ctx context.Context, names []string) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	images := make(chan string)
	var wg sync.WaitGroup
	for range askers {
		wg.Go(func() {
			for image := range images {
				if err := c.ask(ctx, image); err != nil {
					cancel(err)
				}
			}
		})
	}
	for _, image := range slices.Sorted(maps.Keys(followed(names))) {
		if ctx.Err() != nil {
			break
		}
		images <- image
	}
	close(images)
	wg.Wait()
	return context.Cause(ctx)
}

// AskAbout asks the registries for the images of services of a stack, and returns
// the states of these services, by name (States).
func (c *Checker) AskAbout(ctx context.Context, st *store.Stack, services []string) (map[string]State, error) {
	var names []string
	for _, i := range c.Images(ctx, st) {
		if slices.Contains(services, i.Service) && !neverDownloaded(i) {
			names = append(names, i.Image)
		}
	}
	if err := c.Ask(ctx, names); err != nil {
		return nil, err
	}
	containers, err := c.Docker.List(ctx)
	if err != nil {
		return nil, err
	}
	states, err := c.States(ctx, []*store.Stack{st}, containers)
	return states[st.Name], err
}

func (c *Checker) ask(ctx context.Context, image string) error {
	digest, err := c.Registry.Digest(ctx, image)
	var why *registry.Error
	switch {
	case err == nil:
		return c.Store.SaveImageAnswer(ctx, image, digest, "")
	case !errors.As(err, &why):
		return err // the check was interrupted
	}
	c.Log.Info("an image could not be checked", "image", image, "err", why)
	if why.Reason.Lasting() {
		return c.Store.SaveImageAnswer(ctx, image, "", string(why.Reason))
	}
	return c.Store.SaveImageFailure(ctx, image, string(why.Reason))
}

// Downloads is called before Docker may download images. The function it returns
// is called after: what was downloaded is then the registry's last answer, so
// that a service on an image newer than the last check has no Update available.
func (c *Checker) Downloads(ctx context.Context, names []string) (done func(context.Context)) {
	images := followed(names)
	before := map[string]docker.ImageDigests{}
	for key := range images {
		d, err := c.Docker.ImageDigests(ctx, key)
		if err != nil && !errors.Is(err, docker.ErrNoImage) {
			delete(images, key) // no telling what changes
			continue
		}
		before[key] = d
	}
	return func(ctx context.Context) {
		for key, img := range images {
			after, err := c.Docker.ImageDigests(ctx, key)
			if err != nil {
				continue // not downloaded, or Docker does not answer
			}
			if digest := brought(img, before[key], after); digest != "" {
				if err := c.Store.SaveImageAnswer(ctx, key, digest, ""); err != nil {
					c.Log.Error("recording a downloaded image failed", "image", key, "err", err)
				}
			}
		}
	}
}

// brought is the registry's digest that a download gave a name, "" when it
// changed nothing.
func brought(img registry.Image, before, after docker.ImageDigests) string {
	for _, d := range after.Registry {
		from, err := registry.ParseName(d)
		if err != nil || from.Registry != img.Registry || from.Repository != img.Repository {
			continue
		}
		if after.ID != before.ID || !slices.Contains(before.Registry, d) {
			return from.Digest
		}
	}
	return ""
}
