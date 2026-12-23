package docker

import (
	"context"

	cerrdefs "github.com/containerd/errdefs"
)

// ImageDigests are the digests that identify an image of the server.
type ImageDigests struct {
	ID string
	// Registry are those it had in the registries it came from, each after the
	// name of its repository ("nginx@sha256:…"). Docker may have none left.
	Registry []string
}

// ImageDigests returns the digests of an image of the server, by its ID or one
// of its names (ErrNoImage when there is none).
func (c *Client) ImageDigests(ctx context.Context, ref string) (ImageDigests, error) {
	res, err := c.api.ImageInspect(ctx, ref)
	if cerrdefs.IsNotFound(err) {
		return ImageDigests{}, ErrNoImage
	}
	return ImageDigests{ID: res.ID, Registry: res.RepoDigests}, err
}
