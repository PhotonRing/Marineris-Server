package updatecheck

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/registry"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
)

// States of a service.
const (
	UpToDate    = "up_to_date"
	Available   = "update_available"
	Pinned      = "pinned"      // by digest, or never downloaded: it has no Updates
	Uncheckable = "uncheckable" // Reason says why
	NotChecked  = "not_checked"
)

// NotApplied is the Reason of a service that is not checked because its
// containers run the image of another name: that of the file before it was saved.
const NotApplied = "not_applied"

// State is what is known of the image of a service.
type State struct {
	State string `json:"state"`
	// Tag is the tag the service follows, "" when it follows none.
	Tag string `json:"tag,omitempty"`
	// Reason is a lasting registry.Reason, or NotApplied.
	Reason string `json:"reason,omitempty"`
	// Failure is why the last check brought no answer, when the next one may: the
	// state is then the one known before.
	Failure string `json:"failure,omitempty"`
	// Left is why the service no longer runs the image it has available, when it
	// did: store.LeftByFailure or store.LeftByHand.
	Left string `json:"left,omitempty"`
	// CheckedAt is when the answer this state comes from was given.
	CheckedAt *time.Time `json:"checked_at,omitempty"`
}

// Settled tells that a service has nothing to download: it runs what its
// registry gives now, or follows no tag.
func (s State) Settled() bool { return s.State == Pinned || s.State == UpToDate && s.Failure == "" }

// Installable tells that an Automatic update may give a service the image its
// registry has: a newer one, known from the last check, that the service has not
// left.
func (s State) Installable() bool { return s.State == Available && s.Failure == "" && s.Left == "" }

// service names a service of a stack.
type service struct{ stack, name string }

// byService gives the containers of the services; Marineris's own are not checked.
func byService(containers []docker.Container) map[service][]docker.Container {
	out := map[service][]docker.Container{}
	for _, c := range containers {
		if c.Stack != "" && !c.System {
			key := service{c.Stack, c.Service}
			out[key] = append(out[key], c)
		}
	}
	return out
}

// States returns the state of the services of stacks, by stack then service.
// Those without a container have none, nor those Docker does not answer about.
func (c *Checker) States(ctx context.Context, list []*store.Stack, containers []docker.Container) (map[string]map[string]State, error) {
	answers, err := c.Store.ImageAnswers(ctx)
	if err != nil {
		return nil, err
	}
	own := byService(containers)
	r := &reader{docker: c.Docker, answers: answers, digests: map[string][]string{}}
	out := map[string]map[string]State{}
	for _, st := range list {
		states := map[string]State{}
		out[st.Name] = states
		if !slices.ContainsFunc(containers, func(c docker.Container) bool { return c.Stack == st.Name }) {
			continue
		}
		images, err := c.Store.ServiceImages(ctx, st.Name)
		if err != nil {
			return nil, err
		}
		for _, i := range c.Images(ctx, st) {
			runs := own[service{st.Name, i.Service}]
			if len(runs) == 0 {
				continue
			}
			if state, err := r.state(ctx, i, runs, images[i.Service].Left); err == nil {
				states[i.Service] = state
			} else {
				c.Log.Warn("reading the image of a service failed", "stack", st.Name, "service", i.Service, "err", err)
			}
		}
	}
	return out, nil
}

// reader compares services with the answers of the registries, and asks Docker
// about each image once.
type reader struct {
	docker  Docker
	answers map[string]store.ImageAnswer
	digests map[string][]string // by image ID
}

// state is that of a service; left is the image it last left, if any.
func (r *reader) state(ctx context.Context, i stacks.ServiceImage, runs []docker.Container, left *store.LeftImage) (State, error) {
	img, err := registry.ParseName(i.Image)
	var why *registry.Error
	switch {
	case IsPinned(i):
		return State{State: Pinned}, nil
	case errors.As(err, &why):
		return State{State: Uncheckable, Reason: string(why.Reason)}, nil
	}
	if slices.ContainsFunc(runs, func(c docker.Container) bool { return namedOtherwise(c, img) }) {
		return State{State: NotChecked, Tag: img.Tag, Reason: NotApplied}, nil
	}
	a := r.answers[img.String()]
	out := State{State: NotChecked, Tag: img.Tag, Failure: a.Failure, CheckedAt: a.At}
	switch {
	case a.Reason != "":
		out.State, out.Reason = Uncheckable, a.Reason
	case a.Digest != "":
		out.State = UpToDate
		for _, c := range runs {
			same, err := r.isFrom(ctx, c.ImageID, a.Digest)
			if err != nil {
				return State{}, err
			}
			if !same {
				out.State = Available
			}
		}
		if out.State == Available && left != nil && left.Name == i.Image && slices.Contains(left.Digests, a.Digest) {
			out.Left = left.Why
		}
	}
	return out, nil
}

// namedOtherwise tells whether a container was made from another image name.
// Docker shows the ID of the image when its name has moved to another one: the
// name is then not known, and taken for the same.
func namedOtherwise(c docker.Container, img registry.Image) bool {
	made, err := registry.ParseName(c.Image)
	return err == nil && made.String() != img.String()
}

// isFrom tells whether an image of the server is the one of a registry's digest.
func (r *reader) isFrom(ctx context.Context, id, digest string) (bool, error) {
	if id == digest {
		return true, nil
	}
	known, asked := r.digests[id]
	if !asked {
		d, err := r.docker.ImageDigests(ctx, id)
		if err != nil && !errors.Is(err, docker.ErrNoImage) {
			return false, err
		}
		known = Digests(id, d)
		r.digests[id] = known
	}
	return slices.Contains(known, digest), nil
}

// Digests are those a registry may know an image of the server by. Docker's
// containerd image store uses the registry's digest as the ID, and forgets the
// registry's digests of an image that lost its tag; the older store has another
// ID, and keeps them.
func Digests(id string, d docker.ImageDigests) []string {
	out := []string{id}
	for _, name := range d.Registry {
		if img, err := registry.ParseName(name); err == nil && !slices.Contains(out, img.Digest) {
			out = append(out, img.Digest)
		}
	}
	return out
}
