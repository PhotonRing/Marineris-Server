package api

import (
	"context"
	"slices"
	"time"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/stacks"
)

// Docker quotes the options of a volume that it cannot mount, the password of a
// Network share among them. The server only knows Docker and the stacks through
// what is here, so that the errors of what mounts or removes volumes are explained
// when they are about a mount (stacks.ExplainMount), then masked, before anything
// tells them: an answer, the audit log, an Update, the log.

// maskedDocker is a DockerAPI whose errors hold no password.
type maskedDocker struct{ DockerAPI }

// maskedStacks is a StacksAPI whose errors hold no password.
type maskedStacks struct {
	StacksAPI
	docker DockerAPI // nil without Docker
}

// explainAndMask explains an error about a mount, then masks the passwords of the
// volumes Docker has, which may be older than the files of their stacks, and of others.
func explainAndMask(ctx context.Context, d DockerAPI, err error, others []map[string]string) error {
	if err == nil {
		return nil
	}
	known := others
	var volumes []docker.Volume
	if d != nil {
		// What failed may have used all the time there was.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		volumes, _ = d.Volumes(ctx) // without an answer, what is known otherwise
		known = slices.Concat(known, optionsOf(volumes))
	}
	return stacks.MaskError(stacks.ExplainMount(err, volumes...), known...)
}

func optionsOf(volumes []docker.Volume) (out []map[string]string) {
	for _, v := range volumes {
		out = append(out, v.Options)
	}
	return out
}

func (d maskedDocker) mask(ctx context.Context, err error) error {
	return explainAndMask(ctx, d.DockerAPI, err, nil)
}

func (d maskedDocker) Action(ctx context.Context, ref, action string) error {
	return d.mask(ctx, d.DockerAPI.Action(ctx, ref, action))
}

func (d maskedDocker) Remove(ctx context.Context, ref string) error {
	return d.mask(ctx, d.DockerAPI.Remove(ctx, ref))
}

func (d maskedDocker) RemoveVolume(ctx context.Context, name string) error {
	return d.mask(ctx, d.DockerAPI.RemoveVolume(ctx, name))
}

// mask masks an error about a stack, whose file and .env are given when the
// call had them.
func (s maskedStacks) mask(ctx context.Context, err error, composeYAML, env []byte) error {
	if err == nil {
		return nil
	}
	return explainAndMask(ctx, s.docker, err, stacks.DeclaredOptions(composeYAML, env))
}

func (s maskedStacks) Deploy(ctx context.Context, name string, composeYAML, env []byte, accepted []stacks.Acceptance) error {
	return s.mask(ctx, s.StacksAPI.Deploy(ctx, name, composeYAML, env, accepted), composeYAML, env)
}

func (s maskedStacks) Recreate(ctx context.Context, name string, composeYAML, env []byte, accepted []stacks.Acceptance, services []string) error {
	return s.mask(ctx, s.StacksAPI.Recreate(ctx, name, composeYAML, env, accepted, services), composeYAML, env)
}

func (s maskedStacks) DownloadImages(ctx context.Context, d stacks.Definition, services []string) error {
	return s.mask(ctx, s.StacksAPI.DownloadImages(ctx, d, services), d.Compose, d.Env)
}

func (s maskedStacks) ReplaceContainers(ctx context.Context, d stacks.Definition, services []string) error {
	return s.mask(ctx, s.StacksAPI.ReplaceContainers(ctx, d, services), d.Compose, d.Env)
}

func (s maskedStacks) ReplaceStoppedContainers(ctx context.Context, d stacks.Definition, services []string) error {
	return s.mask(ctx, s.StacksAPI.ReplaceStoppedContainers(ctx, d, services), d.Compose, d.Env)
}

func (s maskedStacks) Down(ctx context.Context, name string, removeVolumes bool) ([]stacks.KeptVolume, error) {
	kept, err := s.StacksAPI.Down(ctx, name, removeVolumes)
	return kept, s.mask(ctx, err, nil, nil)
}

func (s maskedStacks) Stop(ctx context.Context, name string) error {
	return s.mask(ctx, s.StacksAPI.Stop(ctx, name), nil, nil)
}

func (s maskedStacks) Move(ctx context.Context, from, to string) error {
	return s.mask(ctx, s.StacksAPI.Move(ctx, from, to), nil, nil)
}

func (s maskedStacks) ShareChanges(ctx context.Context, name string, composeYAML, env []byte, service string) (stacks.ShareChanges, error) {
	c, err := s.StacksAPI.ShareChanges(ctx, name, composeYAML, env, service)
	return c, s.mask(ctx, err, composeYAML, env)
}

func (s maskedStacks) RecreateShares(ctx context.Context, d stacks.Definition, service string, confirmed stacks.ShareChanges) (stacks.RecreatedShares, error) {
	// Afterwards, Docker no longer has the options of the shares it deletes.
	before := stacks.DeclaredOptions(d.Compose, d.Env)
	if s.docker != nil {
		volumes, _ := s.docker.Volumes(ctx)
		before = append(before, optionsOf(volumes)...)
	}
	done, err := s.StacksAPI.RecreateShares(ctx, d, service, confirmed)
	return done, explainAndMask(ctx, s.docker, err, before)
}
