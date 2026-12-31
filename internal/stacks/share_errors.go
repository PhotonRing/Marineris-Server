package stacks

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/photonring/marineris-server/internal/docker"
)

// Docker's errors about the Network shares, recorded from Docker 29.10.2 with real
// servers (NFS-Ganesha, Samba; Linux 7.3) on 2026-12-31. The end of the text
// (of its line, when several things failed) is the error of Linux, and means something else for NFS, for SMB and for a disk: what it
// is about is decided by the volume that Docker has, never by the text.

var (
	// notMounted is how each of them starts when Linux could not mount the share. An
	// application's container keeps the same text, without what comes before.
	notMounted = regexp.MustCompile(`error while mounting volume '/.*?/volumes/([a-zA-Z0-9][a-zA-Z0-9_.-]*)/_data': (.+)`)
	noSuchName = regexp.MustCompile(`^error resolving passed in network volume address: lookup (\S+).*: no such host$`)
	// notPrepared: the share is mounted, and Docker could not copy the files of the
	// image to it, which it does when a volume is empty.
	notPrepared = regexp.MustCompile(`(?m)failed to chmod on /.*?/volumes/([a-zA-Z0-9][a-zA-Z0-9_.-]*)/_data: chmod /.*: (?:operation not permitted|read-only file system)$`)
	notRead     = regexp.MustCompile(`(?m)(?:^|: )open /.*?/volumes/([a-zA-Z0-9][a-zA-Z0-9_.-]*)/_data: permission denied$`)
)

const (
	shareRefuses = "the machine answers, but refuses the connection. Check that the sharing of files is turned on there, and that the address is the right one."
	shareSilent  = "the machine does not answer. Check that it is on, that the address is the right one, and that no firewall is in the way."
	// An NFS server gives the same answers for a folder that is not there and for one
	// that this server may not use.
	nfsNoFolder  = "the machine does not offer this folder to this server. Check the exported folder, and that the machine lets the address of this server use it."
	smbNoFolder  = "the machine has no such share, or no such folder in it. Check the name of the share."
	smbNoAccount = "the machine refuses the account. Check the user and the password, and that this user may open the share."
)

// shareProblems says what the error of Linux means, for each kind of share. One that
// is not there is left as Docker writes it.
var shareProblems = map[ShareKind]map[string]string{
	NFS: {
		"connection refused":        shareRefuses,
		"connection timed out":      shareSilent, // after three minutes
		"no route to host":          shareSilent,
		"no such file or directory": nfsNoFolder,
		"permission denied":         nfsNoFolder,
	},
	SMB: {
		"connection refused":        shareRefuses,
		"operation now in progress": shareSilent, // after ten seconds
		"no route to host":          shareSilent,
		"no such file or directory": smbNoFolder,
		"permission denied":         smbNoAccount,
	},
}

// ShareNotMounted tells whether an error is that of a Network share that could not be
// mounted, whatever the reason, and which volume of Docker it is. The text is that of
// an answer of Docker, or the error that it keeps with a container that did not start.
func ShareNotMounted(text string, volumes []docker.Volume) (docker.Volume, bool) {
	v, _, _ := shareNotMounted(text, volumes)
	return v, v.Name != ""
}

func shareNotMounted(text string, volumes []docker.Volume) (v docker.Volume, share *ShareAddress, why string) {
	found := notMounted.FindStringSubmatch(text)
	if found == nil {
		return docker.Volume{}, nil, ""
	}
	if v, share = findShare(found[1], volumes); share == nil {
		return docker.Volume{}, nil, ""
	}
	return v, share, found[2]
}

// findShare returns a volume of Docker that is a Network share.
func findShare(name string, volumes []docker.Volume) (docker.Volume, *ShareAddress) {
	at := slices.IndexFunc(volumes, func(v docker.Volume) bool { return v.Name == name })
	if at < 0 {
		return docker.Volume{}, nil
	}
	return volumes[at], ShareIn(volumes[at])
}

// explainShare returns the sentence for an error about a Network share, "" when it is
// not one or when its reason is not known.
func explainShare(text string, volumes []docker.Volume) string {
	if v, share, why := shareNotMounted(text, volumes); share != nil {
		if name := noSuchName.FindStringSubmatch(why); name != nil {
			return called(v, share) + fmt.Sprintf(" cannot be mounted: this server finds no machine named %q. Check the name, or give the IP address of the machine.", name[1])
		}
		reason := why[strings.LastIndex(why, ": ")+1:]
		if says := shareProblems[share.Kind][strings.TrimSpace(reason)]; says != "" {
			return called(v, share) + " cannot be mounted: " + says
		}
		return ""
	}
	found, read := notPrepared.FindStringSubmatch(text), false
	if found == nil {
		found, read = notRead.FindStringSubmatch(text), true // recorded for NFS only
	}
	if found == nil {
		return ""
	}
	v, share := findShare(found[1], volumes)
	if share == nil || read && share.Kind != NFS {
		return ""
	}
	return called(v, share) + " cannot take the files of the image. The image has files in the folder where the share is mounted: as the share is empty, Docker copies them there and gives them their owner, " +
		"which the share does not allow. To mount it as it is, add the option nocopy to this mount in compose.yaml (volume: {nocopy: true})."
}

func called(v docker.Volume, share *ShareAddress) string {
	if share.Address == "" {
		return fmt.Sprintf("The Network share %q", v.Name)
	}
	return fmt.Sprintf("The Network share %q (%s)", v.Name, share.Address)
}
