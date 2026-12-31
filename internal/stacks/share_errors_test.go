package stacks

import (
	"errors"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
)

// The volumes of the errors below, as Docker lists them.
var shareVolumes = []docker.Volume{
	{Name: "blog_films", Driver: "local", Options: map[string]string{"type": "nfs", "o": "addr=172.18.0.3,nfsvers=4,nosuid,nodev", "device": ":/films"}},
	{Name: "blog_old", Driver: "local", Options: map[string]string{"type": "nfs", "o": "addr=172.18.0.3,nfsvers=3,nosuid,nodev,nolock", "device": ":/films"}},
	{Name: "blog_photos", Driver: "local", Options: map[string]string{"type": "cifs", "o": "username=u,password=Zebra1,uid=1000,gid=1000,nosuid,nodev", "device": "//172.18.0.3/films"}},
	{Name: "blog_disk", Driver: "local", Options: map[string]string{"type": "ext4", "device": "/dev/sdz9"}},
	{Name: "blog_plugin", Driver: "netshare", Options: map[string]string{"type": "nfs", "o": "addr=172.18.0.3", "device": ":/films"}},
	{Name: "blog_data", Driver: "local"},
}

// What Docker 29.10.2 answers when it mounts them, to the letter but for the names
// of the volumes and what follows "flags" and "data".
func nfsRefused(volume, why string) string {
	return "error while mounting volume '/var/lib/docker/volumes/" + volume + "/_data': failed to mount local volume: mount :/films:/var/lib/docker/volumes/" + volume +
		"/_data, flags: 0x6, data: addr=172.18.0.3,nfsvers=4: " + why
}

func smbRefused(volume, why string) string {
	return "error while mounting volume '/var/lib/docker/volumes/" + volume + "/_data': failed to mount local volume: mount //172.18.0.3/films:/var/lib/docker/volumes/" + volume +
		"/_data, flags: 0x6, data: username=u,password=********,uid=1000,gid=1000: " + why
}

func nameNotFound(volume string) string {
	return "error while mounting volume '/var/lib/docker/volumes/" + volume + "/_data': error resolving passed in network volume address: lookup nas.invalid on 172.17.0.1:53: no such host"
}

func chmodRefused(volume, why string) string {
	folder := "/var/lib/docker/volumes/" + volume + "/_data"
	return "failed to chmod on " + folder + ": chmod " + folder + ": " + why
}

func TestAShareThatFailsIsExplained(t *testing.T) {
	const (
		nfs, nfs3, smb = `The Network share "blog_films" (172.18.0.3:/films)`, `The Network share "blog_old" (172.18.0.3:/films)`, `The Network share "blog_photos" (//172.18.0.3/films)`
		silent         = "does not answer"
		noFolder       = "does not offer this folder to this server"
		noShare        = "has no such share, or no such folder in it"
		account        = "refuses the account"
		copies         = "nocopy: true"
	)
	for text, want := range map[string][2]string{
		nfsRefused("blog_films", "connection refused"):                     {nfs, "refuses the connection"},
		nfsRefused("blog_films", "connection timed out"):                   {nfs, silent},
		nfsRefused("blog_films", "no route to host"):                       {nfs, silent},
		nfsRefused("blog_films", "no such file or directory"):              {nfs, noFolder},
		nfsRefused("blog_old", "permission denied"):                        {nfs3, noFolder},
		nameNotFound("blog_films"):                                         {nfs, `finds no machine named "nas.invalid"`},
		smbRefused("blog_photos", "connection refused"):                    {smb, "refuses the connection"},
		smbRefused("blog_photos", "operation now in progress"):             {smb, silent},
		smbRefused("blog_photos", "no route to host"):                      {smb, silent},
		smbRefused("blog_photos", "no such file or directory"):             {smb, noShare},
		smbRefused("blog_photos", "permission denied"):                     {smb, account},
		nameNotFound("blog_photos"):                                        {smb, `finds no machine named "nas.invalid"`},
		chmodRefused("blog_films", "operation not permitted"):              {nfs, copies},
		chmodRefused("blog_films", "read-only file system"):                {nfs, copies},
		chmodRefused("blog_photos", "read-only file system"):               {smb, copies},
		"open /var/lib/docker/volumes/blog_films/_data: permission denied": {nfs, copies},
	} {
		for _, before := range []string{"", "Error response from daemon: ", "Error response from daemon: Cannot restart container blog-app-1: ", "Error response from daemon: failed to populate volume: "} {
			raw := errors.New(strings.ReplaceAll(before+text, "/var/lib/docker/volumes", "/mnt/volumes/d/volumes"))
			err := ExplainMount(raw, shareVolumes...)
			sentence, below, _ := strings.Cut(err.Error(), "\n")
			if !strings.HasPrefix(sentence, want[0]) || !strings.Contains(sentence, want[1]) || below != "Docker's answer: "+raw.Error() || !errors.Is(err, raw) {
				t.Errorf("%s\n is explained by %s\n want %s ... %s", raw, err, want[0], want[1])
			}
			v, ok := ShareNotMounted(raw.Error(), shareVolumes)
			if mounts := !strings.Contains(want[1], copies); ok != mounts || ok && !strings.Contains(want[0], `"`+v.Name+`"`) {
				t.Errorf("%s\n is a share that is not mounted: %v %s", raw, ok, v.Name)
			}
		}
	}
}

// A deployment that makes a share again can fail twice: the errors follow each other.
func TestAShareIsExplainedAmongOtherErrors(t *testing.T) {
	for _, text := range []string{nfsRefused("blog_films", "connection refused"), chmodRefused("blog_films", "operation not permitted")} {
		other := errors.New("the container web could not be stopped")
		for _, err := range []error{errors.Join(other, errors.New(text)), errors.Join(errors.New(text), other)} {
			if got := ExplainMount(err, shareVolumes...).Error(); !strings.HasPrefix(got, `The Network share "blog_films"`) || !strings.HasSuffix(got, "\nDocker's answer: "+err.Error()) {
				t.Errorf("%q is explained by %q", err, got)
			}
		}
	}
}

// The same words mean something else for another volume, or nothing certain.
func TestAnErrorThatIsNotOfAShareStaysAsItIs(t *testing.T) {
	for _, text := range []string{
		nfsRefused("blog_disk", "no such file or directory"),
		nfsRefused("blog_plugin", "connection refused"),
		nfsRefused("blog_data", "permission denied"),
		nfsRefused("other_films", "connection refused"),
		chmodRefused("blog_data", "operation not permitted"),
		"open /var/lib/docker/volumes/blog_data/_data: permission denied",
		"open /var/lib/docker/volumes/blog_photos/_data: permission denied", // not recorded
		"connection refused",
	} {
		if err := ExplainMount(errors.New(text), shareVolumes...); err.Error() != text {
			t.Errorf("%s: not as it is: %s", text, err)
		}
		if _, ok := ShareNotMounted(text, shareVolumes); ok {
			t.Errorf("%s: taken for a share that is not mounted", text)
		}
	}
	// A share that is not mounted, for a reason that has no sentence.
	for _, text := range []string{
		nfsRefused("blog_films", "invalid argument"),
		nfsRefused("blog_films", "connection refused by something else"),
		smbRefused("blog_photos", "operation not supported"),
	} {
		if err := ExplainMount(errors.New(text), shareVolumes...); err.Error() != text {
			t.Errorf("%s: not as it is: %s", text, err)
		}
		if v, ok := ShareNotMounted(text, shareVolumes); !ok || v.Name == "" {
			t.Errorf("%s: not taken for a share that is not mounted", text)
		}
	}
}
