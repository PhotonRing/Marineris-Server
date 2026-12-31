package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
)

// failingStacks and failingDocker fail with the same error, and do not say which
// volumes there are.
type failingStacks struct {
	StacksAPI
	err error
}

func (f failingStacks) Down(context.Context, string, bool) ([]stacks.KeptVolume, error) {
	return nil, f.err
}
func (f failingStacks) Stop(context.Context, string) error         { return f.err }
func (f failingStacks) Move(context.Context, string, string) error { return f.err }

type failingDocker struct {
	DockerAPI
	err error
}

func (f failingDocker) Volumes(context.Context) ([]docker.Volume, error) { return nil, f.err }
func (f failingDocker) Action(context.Context, string, string) error     { return f.err }
func (f failingDocker) Remove(context.Context, string) error             { return f.err }
func (f failingDocker) RemoveVolume(context.Context, string) error       { return f.err }

func TestAPasswordIsMaskedWhenDockerDoesNotListItsVolumes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	for _, data := range []string{"username=u,password=********,,Tail2,uid=1000", "username=u,pass=Zebra1 Tail2,Tail3", "password=********,Tail2,ro,Tail3: x,soft"} {
		d := failingDocker{err: mountError(data)}
		m := maskedStacks{failingStacks{err: d.err}, d}
		_, down := m.Down(ctx, "s", true)
		for what, err := range map[string]error{
			"start": maskedDocker{d}.Action(ctx, "a", "start"), "removal": maskedDocker{d}.Remove(ctx, "a"), "of a volume": maskedDocker{d}.RemoveVolume(ctx, "v"),
			"stop": m.Stop(ctx, "s"), "rename": m.Move(ctx, "s", "z"), "deletion": down,
		} {
			if text := err.Error(); strings.Contains(text, "Zebra") || strings.Contains(text, "Tail") || !strings.HasSuffix(text, ": connection refused") || !errors.Is(err, d.err) {
				t.Errorf("%s, %s: %s", data, what, text)
			}
		}
	}
}
