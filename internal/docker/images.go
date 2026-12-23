package docker

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// ErrNoImage is returned for an image that is not on the server.
var ErrNoImage = errors.New("docker: no such image on this server")

// imageID is a full image ID: the only way the socket proxy lets an image be
// tagged or deleted.
var imageID = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// noImage is a full image ID that no image has.
var noImage = "sha256:" + strings.Repeat("0", 64)

// MayChangeImages tells whether the socket proxy lets images be tagged and
// deleted: a compose.yml from before 0.2.8 does not. It asks for both with an
// image that cannot exist, so nothing is ever changed: Docker does not find it,
// or the proxy refuses the request before Docker sees it.
func (c *Client) MayChangeImages(ctx context.Context) (bool, error) {
	_, err := c.api.ImageTag(ctx, client.ImageTagOptions{Source: noImage, Target: "marineris.invalid/none:none"})
	if passed, err := reachedDocker(err); !passed {
		return false, err
	}
	_, err = c.api.ImageRemove(ctx, noImage, client.ImageRemoveOptions{})
	return reachedDocker(err)
}

// reachedDocker reads the answer to a request about noImage.
func reachedDocker(err error) (bool, error) {
	switch {
	case cerrdefs.IsNotFound(err):
		return true, nil
	case cerrdefs.IsPermissionDenied(err):
		return false, nil
	case err == nil:
		return false, errors.New("docker: an image that cannot exist was found")
	}
	return false, err
}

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
