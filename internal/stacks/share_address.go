package stacks

import (
	"net/netip"
	"regexp"
	"strings"

	"github.com/photonring/marineris-server/internal/docker"
)

// ShareAddress says which Network share a volume of Docker is. It holds nothing
// else of its options.
type ShareAddress struct {
	Kind ShareKind `json:"kind"`
	// Address is nas:/films or //nas/films. It is empty when the options are
	// written in a way that leaves a doubt.
	Address string `json:"address,omitempty"`
}

// ShareIn returns the share a volume of Docker is, whoever made it; nil for
// another volume.
func ShareIn(v docker.Volume) *ShareAddress {
	kind := ShareOf(v.Options)
	if v.Driver != "local" || kind == "" {
		return nil
	}
	s := &ShareAddress{Kind: kind}
	switch kind {
	case NFS:
		s.Address = nfsAddress(v.Options)
	case SMB:
		s.Address = smbAddress(v.Options)
	}
	return s
}

// isServer reports whether a server is written plainly. Docker's options have no
// variables any more: a "$" is part of the text.
func isServer(server string) bool {
	return !strings.Contains(server, "$") && checkServer(server) == nil
}

func nfsAddress(options map[string]string) string {
	s, ok := readNFS(options)
	if !ok || !isServer(s.Server) {
		return ""
	}
	if ip, err := netip.ParseAddr(s.Server); err == nil && ip.Is6() {
		s.Server = "[" + s.Server + "]"
	}
	return s.Server + ":" + s.Folder
}

// smbDevice is a server and a share, with a folder of it or not.
var smbDevice = regexp.MustCompile(`^//([^/\\]+)((?:/[^/\\]+)+)/?$`)

// smbAddress reads //server/share. As for NFS, the server that "addr" (or "ip")
// gives is the one that Linux connects to.
func smbAddress(options map[string]string) string {
	device := smbDevice.FindStringSubmatch(options["device"])
	if device == nil || unseen.MatchString(options["device"]) {
		return ""
	}
	server, given := device[1], false
	list, _ := maskList(options["o"], true) // a password can hold ",addr="
	for option := range strings.SplitSeq(list, ",") {
		written, value, _ := strings.Cut(option, "=")
		switch name := strings.ToLower(strings.TrimSpace(written)); name {
		case "addr", "ip":
			if given || name != written {
				return ""
			}
			server, given = value, true
		case "unc", "source", "prefixpath":
			return "" // another address than the device
		}
	}
	if !isServer(server) {
		return ""
	}
	return "//" + server + device[2]
}
