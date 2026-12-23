package registry

import (
	"errors"
	"net/url"

	"github.com/distribution/reference"
	"github.com/opencontainers/go-digest"
)

// Image is an image name as Docker reads it, with nothing left implicit.
type Image struct {
	// Registry is the host that serves the image, with its port if the name
	// has one: "docker.io" for Docker Hub.
	Registry string
	// Repository is the name there: "library/nginx" for "nginx".
	Repository string
	// Tag is the tag followed, "latest" when the name gives none. It is empty
	// when there is a digest: Docker then ignores the tag.
	Tag string
	// Digest pins the image; empty for most names.
	Digest string
}

// ParseName reads an image name. A name no registry can serve, such as the ID
// of an image, is an *Error with the reason NotFromRegistry.
func ParseName(name string) (Image, error) {
	if _, err := digest.Parse(name); err == nil {
		// Docker looks for an image it has; the parser below would read the tag
		// of an image named "sha256".
		return Image{}, &Error{NotFromRegistry, errors.New("the ID of an image, not a name")}
	}
	ref, err := reference.ParseDockerRef(name)
	if err != nil {
		return Image{}, &Error{NotFromRegistry, err}
	}
	img := Image{Registry: reference.Domain(ref), Repository: reference.Path(ref)}
	switch r := ref.(type) {
	case reference.Canonical:
		img.Digest = r.Digest().String()
	case reference.Tagged:
		img.Tag = r.Tag()
	}
	// Docker's grammar lets through hosts that are none, such as "[0]:0".
	if _, err := url.Parse(img.manifestURL()); err != nil {
		return Image{}, &Error{NotFromRegistry, err}
	}
	return img, nil
}

// String is the full name: two names of the same image give the same one.
func (i Image) String() string {
	if i.Digest != "" {
		return i.Registry + "/" + i.Repository + "@" + i.Digest
	}
	return i.Registry + "/" + i.Repository + ":" + i.Tag
}

// host is where the registry's API answers.
func (i Image) host() string {
	if i.Registry == "docker.io" {
		return "registry-1.docker.io"
	}
	return i.Registry
}

// manifestURL is what to ask the registry for.
func (i Image) manifestURL() string {
	// One of the two is empty.
	return (&url.URL{Scheme: "https", Host: i.host(), Path: "/v2/" + i.Repository + "/manifests/" + i.Tag + i.Digest}).String()
}
