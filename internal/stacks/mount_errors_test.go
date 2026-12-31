package stacks

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// The errors are those of Docker 29.10.2, to the letter: its API, for a start and
// a restart, and Compose.
func TestAMountThatFailsIsExplained(t *testing.T) {
	const missing = "cannot access path /var/lib/docker/volumes/blog_data/_data/no/such: lstat /var/lib/docker/volumes/blog_data/_data/no: no such file or directory"
	const private = "path /srv/my disks/films is mounted on /srv/my disks but it is not a shared or slave mount"
	for text, want := range map[string][]string{
		missing:                                  {`"no/such"`, `"blog_data"`},
		"Error response from daemon: " + missing: {`"no/such"`, `"blog_data"`},
		"Error response from daemon: Cannot restart container blog-app-1: " + missing:                                                                        {`"no/such"`, `"blog_data"`},
		strings.ReplaceAll(missing, "/var/lib/docker/volumes", "/mnt/volumes/d/volumes"):                                                                     {`"no/such"`, `"blog_data"`},
		"cannot access path /var/lib/docker/volumes/t03p_v/_data/miss: ing: lstat /var/lib/docker/volumes/t03p_v/_data/miss: ing: no such file or directory": {`"miss: ing"`, `"t03p_v"`},
		private: {`"/srv/my disks/films"`, `"/srv/my disks"`},
		"Error response from daemon: Cannot restart container blog-app-1: " + private: {`"/srv/my disks/films"`, `"/srv/my disks"`},
	} {
		raw := errors.New(text)
		err := ExplainMount(fmt.Errorf("deploy: %w", raw))
		sentence, below, _ := strings.Cut(err.Error(), "\n")
		for _, w := range want {
			if !strings.Contains(sentence, w) {
				t.Errorf("%s\n is explained by %s\n without %s", text, sentence, w)
			}
		}
		var explained *MountError
		if below != "Docker's answer: deploy: "+text || !errors.Is(err, raw) || !errors.As(err, &explained) {
			t.Errorf("%s\n is not below: %s", text, below)
		}
		if again := ExplainMount(fmt.Errorf("app: %w", err)); strings.Count(again.Error(), "Docker's answer") != 1 {
			t.Errorf("explained twice: %s", again)
		}
	}
	for _, text := range []string{
		"no space left on device",
		"path /srv/a is mounted on /srv but it is not a shared mount",
		"path concatenation escapes the base directory, base: /var/lib/docker/volumes/v/_data, subpath: link",
		"cannot access path /var/lib/docker/volumes/v/_data/a: lstat /var/lib/docker/volumes/v/_data/a: permission denied",
	} {
		raw := errors.New(text)
		if err := ExplainMount(raw); !errors.Is(err, raw) || err.Error() != text {
			t.Errorf("%s: not as it is: %s", text, err)
		}
	}
	if ExplainMount(nil) != nil {
		t.Error("an error out of nothing")
	}
}
