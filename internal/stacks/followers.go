package stacks

import "slices"

// InOrder puts each service after those it needs.
func InOrder(images []ServiceImage) []ServiceImage {
	var out []ServiceImage
	seen := map[string]bool{}
	var add func(name string)
	add = func(name string) {
		n := slices.IndexFunc(images, func(i ServiceImage) bool { return i.Service == name })
		if n < 0 || seen[name] {
			return
		}
		seen[name] = true
		for _, needed := range images[n].Needs {
			add(needed)
		}
		out = append(out, images[n])
	}
	for _, i := range images {
		add(i.Service)
	}
	return out
}

// WithFollowers adds to services their followers: those that share a namespace of
// one of them, directly or not. They are cut off when its containers are replaced
// or start again, until they are too.
func WithFollowers(images []ServiceImage, services []string) []string {
	out := slices.Clone(services)
	for grown := true; grown; {
		grown = false
		for _, i := range images {
			if !slices.Contains(out, i.Service) && i.sharesOneOf(out) {
				out, grown = append(out, i.Service), true
			}
		}
	}
	return out
}

// LeftBehind returns the followers that Compose did not take along when it
// replaced the containers of services. It does so for those of the services it
// is given, unless they name the container they follow.
func LeftBehind(images []ServiceImage, replaced []string) []string {
	all := WithFollowers(images, replaced)
	var left []string
	for _, i := range images {
		if i.sharesOneOf(all) && (i.SharesByName || !slices.Contains(replaced, i.Service)) {
			left = append(left, i.Service)
		}
	}
	return WithFollowers(images, left)
}

func (i ServiceImage) sharesOneOf(services []string) bool {
	return slices.ContainsFunc(i.Shares, func(name string) bool { return slices.Contains(services, name) })
}
