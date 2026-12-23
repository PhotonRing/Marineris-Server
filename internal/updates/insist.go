package updates

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/store"
)

// askLimit ends one question to a Docker that says nothing.
const askLimit = 30 * time.Second

// insist does something of a return, and does it again for as long as Docker does
// not answer: watchLimit at most, and once each when it has been silent for
// longer. What Docker answers, a refusal included, is final.
func (m *Manager) insist(ctx context.Context, op *operation, do func(context.Context) error) error {
	for {
		err := do(ctx)
		if err == nil || ctx.Err() != nil || !m.silent(ctx, err) {
			op.silentSince = time.Time{}
			return err
		}
		now := m.Clock.Now()
		if op.silentSince.IsZero() {
			op.silentSince = now
			m.Log.Warn("the return of an update waits for Docker to answer", "stack", op.Stack, "err", err)
		}
		if now.Sub(op.silentSince) >= watchLimit {
			return errors.New(noAnswer(err))
		}
		if err := m.Clock.Sleep(ctx, watchEvery); err != nil {
			return err
		}
	}
}

// silent tells whether Docker gave no answer, from the error of a request or
// because it still gives none.
func (m *Manager) silent(ctx context.Context, err error) bool {
	if errors.Is(err, docker.ErrNoImage) {
		return false
	}
	if client.IsErrConnectionFailed(err) || cerrdefs.IsUnavailable(err) {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, askLimit)
	defer cancel()
	_, err = m.Docker.List(ctx)
	return err != nil
}

// tagAgain points the name of an image to one of this server.
func (m *Manager) tagAgain(ctx context.Context, op *operation, id, name string) error {
	err := m.insist(ctx, op, func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, tagLimit)
		defer cancel()
		return m.Docker.TagImage(ctx, id, name)
	})
	if errors.Is(err, docker.ErrNoImage) {
		return errors.New("the previous image is no longer on the server")
	}
	return err
}

// findStayed records which services still run their newer image after a return
// that failed, and says so in its failure: they may not all have.
func (m *Manager) findStayed(ctx context.Context, op *operation) {
	var containers []docker.Container
	err := m.insist(ctx, op, func(ctx context.Context) (err error) {
		ctx, cancel := context.WithTimeout(ctx, askLimit)
		defer cancel()
		containers, err = m.Docker.List(ctx)
		return err
	})
	var stayed, back []string
	for i := range op.Services {
		s := &op.Services[i]
		if s.New == "" {
			continue
		}
		own := containersOf(containers, op.Stack, s.Name)
		// Containers that are not replaced may already run it, with others that do not.
		s.Stayed = (s.Replaced || op.Return) && slices.ContainsFunc(own, func(c docker.Container) bool { return c.ImageID == s.New })
		if err != nil { // what is recorded tells
			returned := s.Made && op.Step == StepReturning
			s.Stayed = (s.Replaced || op.Return) && !returned
		}
		switch {
		case s.Stayed:
			stayed = append(stayed, s.Name)
		case err != nil || len(own) > 0:
			back = append(back, s.Name)
		}
	}
	if len(stayed) == 0 || op.ReturnFailure == nil {
		return
	}
	op.ReturnFailure.Reason += "; still on the newer image: " + strings.Join(stayed, ", ")
	if len(back) > 0 {
		op.ReturnFailure.Reason += "; on the previous one: " + strings.Join(back, ", ")
	}
}

// onServer tells whether the server has an image. Docker not answering is not
// taken for an image that is gone.
func (m *Manager) onServer(ctx context.Context, id string) bool {
	_, err := m.Docker.ImageID(ctx, id)
	return !errors.Is(err, docker.ErrNoImage)
}

// refusedToo adds what was refused before under the same name to an image that a
// service leaves. Why stays that of a failure: what failed is newer than what
// someone returned from afterwards, and is what the registry still gives.
func refusedToo(l, before *store.LeftImage) *store.LeftImage {
	if before == nil || before.Name != l.Name {
		return l
	}
	digests := slices.Clone(before.Digests)
	for _, d := range l.Digests {
		if !slices.Contains(digests, d) {
			digests = append(digests, d)
		}
	}
	l.Digests = digests
	if before.Why == store.LeftByFailure {
		l.Why = store.LeftByFailure
	}
	return l
}
