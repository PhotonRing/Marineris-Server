package docker

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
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

// ImageNames returns the names that lead to an image of this server, given by
// its ID (ErrNoImage when it is gone). One that was downloaded by its digest has
// that name: with containerd's image store, Docker only gives such a digest while
// something asks for it. With the older store it always does, and it is no name.
func (c *Client) ImageNames(ctx context.Context, id string) ([]string, error) {
	res, err := c.api.ImageInspect(ctx, id)
	if cerrdefs.IsNotFound(err) {
		return nil, ErrNoImage
	}
	if err != nil {
		return nil, err
	}
	names := slices.Clone(res.RepoTags)
	for _, d := range res.RepoDigests {
		if strings.HasSuffix(d, "@"+id) {
			names = append(names, d)
		}
	}
	return names, nil
}

// ImagesInUse returns the IDs of the images that containers were made from,
// running or not. Unlike List, it counts the holders.
func (c *Client) ImagesInUse(ctx context.Context) (map[string]bool, error) {
	res, err := c.api.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, s := range res.Items {
		out[s.ImageID] = true
	}
	return out, nil
}

// DeleteImage deletes an image of this server, given by its full ID (ErrNoImage
// when it is gone). It is never forced: Docker refuses while a container has it.
// But Docker deletes an image that has one name, and the name with it: whoever
// calls checks ImageNames first.
func (c *Client) DeleteImage(ctx context.Context, id string) error {
	if !imageID.MatchString(id) {
		return fmt.Errorf("docker: %q is not a full image ID", id)
	}
	_, err := c.api.ImageRemove(ctx, id, client.ImageRemoveOptions{})
	if cerrdefs.IsNotFound(err) {
		return ErrNoImage
	}
	return err
}
