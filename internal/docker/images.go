package docker

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// ErrNoImage is returned for an image that is not on the server.
var ErrNoImage = errors.New("docker: no such image on this server")

// imageID is a full image ID: the only way the socket proxy lets an image be
// tagged or deleted.
var imageID = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// ImageID returns the ID of the image a name points to on this server
// (ErrNoImage when there is none).
func (c *Client) ImageID(ctx context.Context, name string) (string, error) {
	res, err := c.api.ImageInspect(ctx, name)
	if cerrdefs.IsNotFound(err) {
		return "", ErrNoImage
	}
	return res.ID, err
}

// TagImage makes a name point to an image of this server, given by its full ID
// (ErrNoImage when it is gone).
func (c *Client) TagImage(ctx context.Context, id, name string) error {
	if !imageID.MatchString(id) {
		return fmt.Errorf("docker: %q is not a full image ID", id)
	}
	_, err := c.api.ImageTag(ctx, client.ImageTagOptions{Source: id, Target: name})
	if cerrdefs.IsNotFound(err) {
		return ErrNoImage
	}
	return err
}
