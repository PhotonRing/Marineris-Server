package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/opencontainers/go-digest"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/registry"
	"github.com/photonring/marineris-server/internal/stacks"
)

// fakeClock is the time the Updates wait by. Sleeping moves it on at once: no
// test waits.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
	// onSleep, when set, is called before each sleep, by the Update itself.
	onSleep func()
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	hook := c.onSleep
	c.mu.Unlock()
	if hook != nil {
		hook()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return ctx.Err()
}

// moment is what a container says of itself from some time after its start,
// until its next moment.
type moment struct {
	after         time.Duration
	state, health string
	restarts      int
	exitCode      int
}

// Lives of containers, for the images of the tests.
var (
	staysUp        = []moment{{state: "running"}}
	becomesHealthy = []moment{{state: "running", health: "starting"}, {after: 20 * time.Second, state: "running", health: "healthy"}}
)

// fakeEngine is what fakeDocker and fakeStacks share: the images of the server
// and of the registries, and the containers that Compose makes from them. A
// container lives as its image says. Stacks whose images it does not know are
// none of its business: Compose's calls are then only recorded.
type fakeEngine struct {
	clock *fakeClock

	mu sync.Mutex
	// lives is what the containers of an image do, by image ID; an image that is
	// not there is not on the server.
	lives map[string][]moment
	// tags is the image each name points to on the server, and registry what a
	// download of the name brings.
	tags     map[string]string
	registry map[string]published
	// olderStore: Docker's image store before containerd's, where the ID of an
	// image is not the registry's digest. cameFrom are then the names an image was
	// downloaded under, by ID: Docker keeps them once the tag has moved.
	olderStore bool
	cameFrom   map[string][]string
	// containers, the oldest first.
	containers []*engineContainer
	made       int
	// healthchecks are those of the images that have one, by ID; Docker's
	// defaults for the others whose lives have a health.
	healthchecks map[string]docker.Healthcheck
	// replicas is how many containers a service has, 1 when it is not there;
	// others is what they do from the second on, by image ID, when not the same.
	replicas map[string]int
	others   map[string][]moment

	// downloadErr fails the downloads, once their images are there when
	// downloadsAnyway is set; replaceErr fails the replacement of containers by
	// those of an image, by ID.
	downloadErr     error
	downloadsAnyway bool
	replaceErr      map[string]error
	// deletions are the images whose deletion was asked for, by ID; deleteErr
	// refuses it.
	deletions []string
	deleteErr error
	// onDownload and onReplace, when set, are called first, by the Update itself.
	onDownload, onReplace func()
}

type published struct {
	id   string
	life []moment
}

type engineContainer struct {
	id, stack, service, image, imageID string
	started                            time.Time
	number                             int // of the containers of its service, from 1
	// state, when set, is "created" or "exited": it does not run.
	state string
	// name is the one its file gives it, if any, and routable that it was
	// attached to the apps network.
	name     string
	routable bool
	// starts counts its starts: each one makes its namespaces anew. joined are
	// the containers whose namespaces it shares, by service, and the start of
	// each it joined them at.
	starts int
	joined map[string]namespaces
}

// namespaces are those of one start of a container.
type namespaces struct {
	id    string
	start int
}

func newFakeEngine() *fakeEngine {
	return &fakeEngine{clock: &fakeClock{now: time.Date(2026, 12, 23, 4, 0, 0, 0, time.UTC)},
		lives: map[string][]moment{}, tags: map[string]string{}, registry: map[string]published{}, replaceErr: map[string]error{}, cameFrom: map[string][]string{},
		healthchecks: map[string]docker.Healthcheck{}, replicas: map[string]int{}, others: map[string][]moment{}}
}

// imageNo is the ID of an image of the tests.
func imageNo(n int) string { return "sha256:" + strings.Repeat(fmt.Sprintf("%02x", n), 32) }

// has puts an image on the server, under a name.
func (f *fakeEngine) has(name, id string, life []moment) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.arrives(name, id, life)
}

// arrives puts an image that comes from a registry on the server. The caller
// holds mu.
func (f *fakeEngine) arrives(name, id string, life []moment) {
	f.lives[id], f.tags[name] = life, id
	if !slices.Contains(f.cameFrom[id], name) {
		f.cameFrom[id] = append(f.cameFrom[id], name)
	}
}

// digestOf is the registry's digest of an image.
func (f *fakeEngine) digestOf(id string) string {
	if f.olderStore {
		return digest.FromString(id).String()
	}
	return id
}

// digests are what Docker says identifies an image, by its ID or a name.
func (f *fakeEngine) digests(ref string) (docker.ImageDigests, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := ref
	for name, tagged := range f.tags {
		if img, err := registry.ParseName(name); err == nil && (name == ref || img.String() == ref) {
			id = tagged
		}
	}
	if _, ok := f.lives[id]; !ok {
		return docker.ImageDigests{}, docker.ErrNoImage
	}
	out := docker.ImageDigests{ID: id}
	for _, name := range f.cameFrom[id] {
		if f.olderStore || f.tags[name] == id {
			out.Registry = append(out.Registry, name[:strings.LastIndex(name, ":")]+"@"+f.digestOf(id))
		}
	}
	return out, nil
}

// publishes makes an image the one the registry gives for a name.
func (f *fakeEngine) publishes(name, id string, life []moment) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.registry[name] = published{id, life}
}

// at is what a container says of itself now.
func (f *fakeEngine) at(c *engineContainer) moment {
	if c.state != "" {
		return moment{state: c.state}
	}
	life := f.lives[c.imageID]
	if other, ok := f.others[c.imageID]; ok && c.number > 1 {
		life = other
	}
	var out moment
	for _, m := range life {
		if f.clock.Now().Sub(c.started) >= m.after {
			out = m
		}
	}
	return out
}

func (f *fakeEngine) summary(c *engineContainer) docker.Container {
	m := f.at(c)
	out := docker.Container{ID: c.id, Name: cmp.Or(c.name, fmt.Sprintf("%s-%s-%d", c.stack, c.service, c.number)), Image: c.image, ImageID: c.imageID,
		Stack: c.stack, Service: c.service, State: m.state, Health: m.health, Ports: []int{}, Networks: []string{c.stack + "_default"}, Routable: c.routable}
	if c.routable {
		out.Networks = append(out.Networks, "marineris-apps")
	}
	return out
}

// attach puts a container on the apps network.
func (f *fakeEngine) attach(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.containers {
		if f.summary(c).Name == name {
			c.routable = true
		}
	}
}

func (f *fakeEngine) list() []docker.Container {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []docker.Container
	for _, c := range f.containers {
		out = append(out, f.summary(c))
	}
	slices.SortStableFunc(out, func(a, b docker.Container) int { return strings.Compare(a.Name, b.Name) }) // as docker.Client.List
	return out
}

// inspect returns a container by ID or name; own is false for an ID the engine
// never gave.
func (f *fakeEngine) inspect(id string) (d *docker.Detail, own bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.containers {
		if s := f.summary(c); s.ID == id || s.Name == id {
			m := f.at(c)
			d := &docker.Detail{Container: f.summary(c), StartedAt: c.started.Format(time.RFC3339Nano), RestartCount: m.restarts, ExitCode: m.exitCode}
			if h, ok := f.healthchecks[c.imageID]; ok {
				d.Healthcheck = &h
			}
			return d, true, nil
		}
	}
	return nil, strings.HasPrefix(id, "engine-"), cerrdefs.ErrNotFound
}

// running is the ID of the image a service runs, "" without a container.
func (f *fakeEngine) running(stack, service string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.containers {
		if c.stack == stack && c.service == service {
			return c.imageID
		}
	}
	return ""
}

// containerOf is the ID of the container of a service.
func (f *fakeEngine) containerOf(stack, service string) string {
	for _, c := range f.list() {
		if c.Stack == stack && c.Service == service {
			return c.ID
		}
	}
	return ""
}

// removes takes the containers of a stack away, or those of some of its services.
func (f *fakeEngine) removes(stack string, services ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.containers = slices.DeleteFunc(f.containers, func(c *engineContainer) bool {
		return c.stack == stack && (len(services) == 0 || slices.Contains(services, c.service))
	})
}

func (f *fakeEngine) tagged(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tags[name]
}

// onServer tells whether the server has an image, by ID.
func (f *fakeEngine) onServer(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.lives[id]
	return ok
}

// loses deletes an image of the server.
func (f *fakeEngine) loses(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.lives, id)
}

// names are those that lead to an image.
func (f *fakeEngine) names(id string) (out []string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.lives[id]; !ok {
		return nil, docker.ErrNoImage
	}
	for name, tagged := range f.tags {
		if tagged == id {
			out = append(out, name)
		}
	}
	return out, nil
}

// delete deletes an image as Docker does when it is given by its ID, without
// force: one that has a single name goes with it.
func (f *fakeEngine) delete(id string) error {
	names, err := f.names(id)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletions = append(f.deletions, id)
	switch {
	case err != nil:
		return err
	case f.deleteErr != nil:
		return f.deleteErr
	case len(names) > 1 || slices.ContainsFunc(f.containers, func(c *engineContainer) bool { return c.imageID == id }):
		return cerrdefs.ErrConflict
	}
	for _, name := range names {
		delete(f.tags, name)
	}
	delete(f.lives, id)
	return nil
}

func (f *fakeEngine) tag(id, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.lives[id]; !ok {
		return docker.ErrNoImage
	}
	f.tags[name] = id
	return nil
}

func (f *fakeEngine) download(ctx context.Context, images []stacks.ServiceImage) error {
	f.mu.Lock()
	hook := f.onDownload
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if f.downloadErr != nil && !f.downloadsAnyway {
		return f.downloadErr
	}
	for _, i := range images {
		p, ok := f.registry[i.Image]
		if !ok {
			return errors.New("manifest unknown: " + i.Image)
		}
		f.arrives(i.Image, p.id, p.life)
	}
	return f.downloadErr
}

// pull does what Compose does before it makes containers: it downloads the
// images the server does not have, and those whose pull_policy asks for it,
// except those a service left (stacks.Manager.SetImagesLeft).
func (f *fakeEngine) pull(images []stacks.ServiceImage, left map[string]bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, i := range images {
		if p, ok := f.registry[i.Image]; ok && (f.tags[i.Image] == "" || i.PullPolicy == "always" && !left[i.Image]) {
			f.arrives(i.Image, p.id, p.life)
		}
	}
}

// replace gives services new containers, from the images on the server. Without
// force, those that already run them are left.
func (f *fakeEngine) replace(stack string, images []stacks.ServiceImage, force bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, i := range images {
		id, ok := f.tags[i.Image]
		if !ok {
			continue // not one of the engine's
		}
		if err := f.replaceErr[id]; err != nil {
			return err
		}
		own := func(c *engineContainer) bool { return c.stack == stack && c.service == i.Service }
		if n := slices.IndexFunc(f.containers, own); n >= 0 && !force && f.containers[n].imageID == id {
			continue
		}
		f.containers = slices.DeleteFunc(f.containers, own)
		joined := map[string]namespaces{}
		for _, shared := range i.Shares {
			for _, c := range f.containers {
				if c.stack == stack && c.service == shared {
					joined[shared] = namespaces{c.id, c.starts}
				}
			}
		}
		for n := range max(1, f.replicas[i.Service]) {
			f.made++
			f.containers = append(f.containers, &engineContainer{id: "engine-" + strconv.Itoa(f.made), stack: stack, service: i.Service, name: i.ContainerName, number: n + 1, image: i.Image, imageID: id, joined: joined, started: f.clock.Now()})
		}
	}
	return nil
}

// sharedFirst puts the services whose namespaces others share first, as Compose
// does.
func sharedFirst(images []stacks.ServiceImage) []stacks.ServiceImage {
	var out []stacks.ServiceImage
	is := func(name string) func(stacks.ServiceImage) bool {
		return func(o stacks.ServiceImage) bool { return o.Service == name }
	}
	// One that is not among them has its container already.
	made := func(name string) bool {
		return slices.ContainsFunc(out, is(name)) || !slices.ContainsFunc(images, is(name))
	}
	for len(out) < len(images) {
		for _, i := range images {
			if !made(i.Service) && !slices.ContainsFunc(i.Shares, func(s string) bool { return !made(s) }) {
				out = append(out, i)
			}
		}
	}
	return out
}

// acts starts, stops or restarts a container, by its name, as Docker does: one
// that shares the namespaces of another needs that one, by its ID, to run.
func (f *fakeEngine) acts(name, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := slices.IndexFunc(f.containers, func(c *engineContainer) bool { return f.summary(c).Name == name })
	if n < 0 {
		return nil // not one of the engine's
	}
	c := f.containers[n]
	if action == "stop" {
		c.state = "exited"
		return nil
	}
	if action == "start" && c.state == "" {
		return nil
	}
	c.state = "exited"
	for service, at := range c.joined {
		shared := slices.IndexFunc(f.containers, func(o *engineContainer) bool { return o.id == at.id })
		if shared < 0 {
			return errors.New("No such container: " + at.id)
		}
		if f.containers[shared].state != "" {
			return errors.New("cannot join the namespace of a non running container: " + at.id)
		}
		c.joined[service] = namespaces{at.id, f.containers[shared].starts}
	}
	c.state, c.started = "", f.clock.Now()
	c.starts++
	return nil
}

// cutOff are the services of a stack left in the namespace of a container that
// is gone or, when they run, that was started again since.
func (f *fakeEngine) cutOff(stack string) (out []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.containers {
		for _, at := range c.joined {
			if c.stack == stack && !slices.ContainsFunc(f.containers, func(o *engineContainer) bool {
				return o.id == at.id && (o.starts == at.start || c.state != "")
			}) {
				out = append(out, c.service)
			}
		}
	}
	return out
}

// halt leaves the containers of services in a state where they do not run.
func (f *fakeEngine) halt(stack, state string, services ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.containers {
		if c.stack == stack && slices.Contains(services, c.service) {
			c.state = state
		}
	}
}

// stateOf is the state of the first container of a service.
func (f *fakeEngine) stateOf(stack, service string) string {
	for _, c := range f.list() {
		if c.Stack == stack && c.Service == service {
			return c.State
		}
	}
	return ""
}

// --- What the server sees of it ------------------------------------------------

func (f *fakeDocker) ImageID(_ context.Context, name string) (string, error) {
	if id := f.engine.tagged(name); id != "" {
		return id, nil
	}
	if f.engine.onServer(name) {
		return name, nil
	}
	return "", docker.ErrNoImage
}

func (f *fakeDocker) ImageDigests(_ context.Context, ref string) (docker.ImageDigests, error) {
	return f.engine.digests(ref)
}

func (f *fakeDocker) TagImage(_ context.Context, id, name string) error {
	return f.engine.tag(id, name)
}

func (f *fakeDocker) ImageNames(_ context.Context, id string) ([]string, error) {
	return f.engine.names(id)
}

func (f *fakeDocker) ImagesInUse(ctx context.Context) (map[string]bool, error) {
	containers, err := f.List(ctx)
	out := map[string]bool{}
	for _, c := range containers {
		out[c.ImageID] = true
	}
	return out, err
}

func (f *fakeDocker) DeleteImage(_ context.Context, id string) error {
	return f.engine.delete(id)
}

func (f *fakeDocker) MayChangeImages(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.imagesAsked++
	return !f.imagesFixed && f.imagesErr == nil, f.imagesErr
}

// of keeps the images of services, all of them when there is none.
func of(images []stacks.ServiceImage, services []string) []stacks.ServiceImage {
	return slices.DeleteFunc(images, func(i stacks.ServiceImage) bool { return len(services) > 0 && !slices.Contains(services, i.Service) })
}

func (f *fakeStacks) DownloadImages(ctx context.Context, d stacks.Definition, services []string) error {
	if _, err := f.manager().Deployable(ctx, d.Name, d.Compose, d.Env, d.Accepted); err != nil {
		return err
	}
	f.record(fmt.Sprintf("download:%s %v", d.Name, services))
	return f.engine.download(ctx, of(f.Images(ctx, d.Name, d.Compose, d.Env), services))
}

func (f *fakeStacks) ReplaceContainers(ctx context.Context, d stacks.Definition, services []string) error {
	if _, err := f.manager().Replaceable(ctx, d); err != nil {
		return err
	}
	f.record(fmt.Sprintf("replace:%s %v", d.Name, services))
	f.engine.mu.Lock()
	hook := f.engine.onReplace
	f.engine.mu.Unlock()
	if hook != nil {
		hook()
	}
	return f.engine.replace(d.Name, of(f.Images(ctx, d.Name, d.Compose, d.Env), services), true)
}

func (f *fakeStacks) ReplaceStoppedContainers(ctx context.Context, d stacks.Definition, services []string) error {
	if _, err := f.manager().Replaceable(ctx, d); err != nil {
		return err
	}
	f.record(fmt.Sprintf("replace stopped:%s %v", d.Name, services))
	if err := f.engine.replace(d.Name, of(f.Images(ctx, d.Name, d.Compose, d.Env), services), true); err != nil {
		return err
	}
	f.engine.halt(d.Name, "created", services...)
	return nil
}
