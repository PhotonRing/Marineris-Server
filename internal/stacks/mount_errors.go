package stacks

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/photonring/marineris-server/internal/docker"
)

// MountError is an error of Docker about a mount, with a sentence that says what
// is wrong. Docker's own text stays below it.
type MountError struct {
	Sentence string
	Err      error // Docker's, as it came
}

func (e *MountError) Error() string { return e.Sentence + "\nDocker's answer: " + e.Err.Error() }
func (e *MountError) Unwrap() error { return e.Err }

// mountProblems are the errors of Docker that ExplainMount knows. Each pattern is
// that of an error recorded from a real Docker; says gets what it matched.
var mountProblems = []struct {
	pattern *regexp.Regexp
	says    func(found []string) string
}{
	{
		// The folder is what the volume's own folder is followed by.
		regexp.MustCompile(`cannot access path /.*?/volumes/([a-zA-Z0-9][a-zA-Z0-9_.-]*)/_data/(.+): lstat /.*: no such file or directory`),
		func(found []string) string {
			return fmt.Sprintf("The volume %q has no folder %q. Docker does not create a sub-folder: create it in the volume first, or correct it in the Mounts of the service.", found[1], found[2])
		},
	},
	{
		regexp.MustCompile(`path (/.*) is mounted on (/.*) but it is not a shared or slave mount`),
		func(found []string) string {
			return fmt.Sprintf("The folder %q cannot follow the disks mounted later: the server mounts its disk (%q) privately, and shows Docker none of them. Untick that option in the Mounts of the service, or make this mount shared on the server.", found[1], found[2])
		},
	},
}

// ExplainMount puts a sentence before an error of Docker about a mount. One that
// is not known stays as it is. It reads Docker's own text: call it before masking. The
// volumes are those Docker has: the same text says something else for each kind.
func ExplainMount(err error, volumes ...docker.Volume) error {
	var explained *MountError
	if err == nil || errors.As(err, &explained) {
		return err
	}
	if says := explainShare(err.Error(), volumes); says != "" {
		return &MountError{Sentence: says, Err: err}
	}
	for _, p := range mountProblems {
		if found := p.pattern.FindStringSubmatch(err.Error()); found != nil {
			return &MountError{Sentence: p.says(found), Err: err}
		}
	}
	return err
}
