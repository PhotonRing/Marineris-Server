package stacks

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
)

func smb(o string) map[string]string {
	return map[string]string{"type": "cifs", "device": "//nas/films", "o": o}
}

func TestWhichVolumesAreShares(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		options map[string]string
		want    ShareKind
	}{
		{map[string]string{"type": "nfs", "o": "addr=10.0.0.2", "device": ":/films"}, NFS},
		{map[string]string{"type": "nfs4", "o": "addr=10.0.0.2", "device": ":/films"}, NFS},
		{smb("username=u,password=p"), SMB},
		{map[string]string{"type": "cifs", "o": "ro,bind", "device": "/srv/films"}, ""}, // Docker mounts the folder
		{map[string]string{"type": "tmpfs", "device": "tmpfs"}, ""},
		{map[string]string{"type": "ext4", "device": "/dev/sdb1"}, ""},
		{nil, ""},
	} {
		if got := ShareOf(c.options); got != c.want {
			t.Errorf("%v: %q, want %q", c.options, got, c.want)
		}
	}
}

func TestMaskingOptionsTwiceChangesNothing(t *testing.T) {
	t.Parallel()
	for _, o := range []string{
		"username=u,password=a,uid=1", "password=a,,b,uid=1", "password=a,b,ro,c", "password=a,,ro", "password=a,ro,,b", "password=", "password=a,", "password=a,,",
		"password=a,,,b", ",password=a", "", "ro",
	} {
		options := smb(o)
		once := MaskOptions(options)
		if twice := MaskOptions(once); !maps.Equal(once, twice) {
			t.Errorf("%q: %v, then %v", o, once, twice)
		}
		if options["o"] != o {
			t.Errorf("%q: the options themselves changed: %v", o, options)
		}
		if got, ok := readCanonical(canonicalOptions(options)); !ok || !maps.Equal(got, options) {
			t.Errorf("%q: read back as %v, %v", o, got, ok)
		}
	}
}

// The errors of Docker 29.10.2 for a container whose SMB share cannot be
// mounted, recorded on 2026-12-31.
func TestPasswordsAreMaskedInTheErrorsOfDocker(t *testing.T) {
	t.Parallel()
	const start = "error while mounting volume '/var/lib/docker/volumes/pwtest/_data': failed to mount local volume: mount //127.0.0.1/films:/var/lib/docker/volumes/pwtest/_data, "
	for _, c := range []struct{ o, text, want string }{
		{"addr=127.0.0.1,username=u,password=Zebra1,Tail2",
			"data: addr=127.0.0.1,username=u,password=********,Tail2: invalid argument",
			"data: addr=127.0.0.1,username=u,password=********: invalid argument"},
		{"addr=127.0.0.1,username=u,password=Zebra1,,Tail2,uid=1000,ro",
			"flags: 0x1, data: addr=127.0.0.1,username=u,password=********,,Tail2,uid=1000: connection refused",
			"flags: 0x1, data: addr=127.0.0.1,username=u,password=********,uid=1000: connection refused"},
		{"addr=127.0.0.1,username=u,pass=Zebra1,uid=1000",
			"data: addr=127.0.0.1,username=u,pass=Zebra1,uid=1000: connection refused",
			"data: addr=127.0.0.1,username=u,pass=********,uid=1000: connection refused"},
		{"addr=127.0.0.1,username=u, password=Zebra1",
			"data: addr=127.0.0.1,username=u, password=Zebra1: invalid argument",
			"data: addr=127.0.0.1,username=u, password=********: invalid argument"},
		{"addr=127.0.0.1,username=u,pass=a b: c,uid=1000",
			"data: addr=127.0.0.1,username=u,pass=a b: c,uid=1000: connection refused",
			"data: addr=127.0.0.1,username=u,pass=********,uid=1000: connection refused"},
		{"addr=127.0.0.1,password=x,b,bsize=4096", // a short end is not looked for in other words
			"data: addr=127.0.0.1,password=********,b,bsize=4096: invalid argument",
			"data: addr=127.0.0.1,password=********,bsize=4096: invalid argument"},
	} {
		if got := MaskText(start+c.text, smb(c.o)); got != start+c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.o, got, start+c.want)
		}
		if got := MaskText(start + c.text); got != start+c.want {
			t.Errorf("%s, no volume known\ngot  %s\nwant %s", c.o, got, start+c.want)
		}
	}
	// Without the volumes, a password ends at an option of SMB, or at the reason.
	for text, want := range map[string]string{
		"password=********: permission denied":                                   "password=********: permission denied",
		"password=********,soft: permission denied":                              "password=********,soft: permission denied",
		"password=********,,a: b,c: permission denied":                           "password=********: permission denied",
		"password=********,,a: b,uid=1,x: permission denied":                     "password=********,uid=1,x: permission denied",
		"password=********,ro,tail,nodev,vers=3: refused":                        "password=********,ro,nodev,vers=3: refused",
		"password=********,tail":                                                 "password=********",
		"password=********,,uid=0,uid=1: refused":                                "password=********,uid=1: refused",
		"pass=x: y,uid=1: refused":                                               "pass=********,uid=1: refused",
		"password=********,a,uid=1: refused\npassword=********,b,gid=2: refused": "password=********,uid=1: refused\npassword=********,gid=2: refused",
		"password=********,a,uid=1: refused; username=u,password=********,b: no": "password=********,uid=1: refused; username=u,password=********: no",
	} {
		if got := MaskText(text); got != want {
			t.Errorf("%s\ngot  %s\nwant %s", text, got, want)
		}
	}
	// Wherever else it is quoted, and when no volume is known.
	if got := MaskText(`bad option "Ze\"bra1" (Ze"bra1)`, smb(`password=Ze"bra1`)); got != `bad option "********" (********)` {
		t.Errorf("quoted: %s", got)
	}
	if got := MaskText("data: pass=Zebra1,uid=1: refused"); got != "data: pass=********,uid=1: refused" {
		t.Errorf("without its volume: %s", got)
	}
	const harmless = "Get https://ghcr.io/v2/: unauthorized: incorrect username or password"
	if got := MaskText(harmless, smb("password=Zebra1")); got != harmless {
		t.Errorf("an error without one: %s", got)
	}
}

func TestAMaskedErrorIsStillTheSameError(t *testing.T) {
	t.Parallel()
	err := MaskError(errors.Join(errors.New("pass=Zebra1"), fs.ErrNotExist))
	if strings.Contains(err.Error(), "Zebra1") || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("masked: %v", err)
	}
	if MaskError(nil) != nil || MaskError(fs.ErrNotExist) != fs.ErrNotExist { //nolint:errorlint // the very same one
		t.Error("an error without a password changed")
	}
}

func TestTheOptionsAFileDeclares(t *testing.T) {
	t.Parallel()
	got := DeclaredOptions([]byte("volumes:\n  a: {driver_opts: {type: cifs, o: 'password=${P}'}}\n  b: {}\n  c:\n"), []byte("P='x y'"))
	if len(got) != 2 || got[0]["o"] != "password=${P}" || got[1]["o"] != "password=x y" {
		t.Errorf("got %v", got)
	}
	if got := DeclaredOptions([]byte("volumes: ["), nil); got != nil {
		t.Errorf("of a file that cannot be read: %v", got)
	}
}

// The error about a file that cannot be loaded quotes it.
func TestAFileThatCannotBeLoadedDoesNotShowItsPassword(t *testing.T) {
	t.Parallel()
	const compose = "services: {a: {image: x}}\nvolumes: {v: {driver_opts: {type: cifs, o: 'username=u,password=Zebra1 ${,Tail2'}}}"
	vs, err := manager(t).Check(t.Context(), "s", []byte(compose), nil)
	if err != nil || len(vs) != 1 || vs[0].Level != Refused {
		t.Fatalf("findings %+v, %v", vs, err)
	}
	if strings.Contains(vs[0].Message, "Zebra1") || strings.Contains(vs[0].Message, "Tail2") {
		t.Errorf("message: %s", vs[0].Message)
	}
}

// An acceptance is worth what it was given for, whatever the password is now.
func TestAcceptancesAreComparedWithoutThePassword(t *testing.T) {
	t.Parallel()
	const compose = "services: {a: {image: x}}\nvolumes: {v: {driver_opts: {type: cifs, device: //nas/films, o: '${O}'}}}"
	check := func(o string, volumes ...docker.Volume) []Violation {
		t.Helper()
		m := manager(t)
		d := installation(t, "marineris", "marineris-apps")
		d.volumes = append(d.volumes, volumes...)
		m.docker = d
		vs, err := m.Check(t.Context(), "s", []byte(compose), []byte("O="+o))
		if err != nil {
			t.Fatal(err)
		}
		return vs
	}
	// Whatever form it is stored in, it is read masked.
	stored, err := json.Marshal([]map[string]string{{"setting": "volumes.v.driver_opts", "by": "admin",
		"value": `{device: //nas/films, o: "username=u,password=Zebra1,uid=1000,move", type: cifs}`}})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := ReadAcceptances(stored)
	if err != nil || len(accepted) != 1 || accepted[0].By != "admin" || strings.Contains(accepted[0].Value, "Zebra1") {
		t.Fatalf("read: %+v, %v", accepted, err)
	}
	for o, want := range map[string]State{
		"username=u,password=Zebra1,uid=1000,move":         StateAccepted,
		"username=u,password=other,uid=1000,move":          StateAccepted,
		"username=u,password=a,,b,uid=1000,move":           StateAccepted,
		"username=u,password=Zebra1,uid=0,move":            StateWaiting,
		"username=v,password=Zebra1,uid=1000,move":         StateWaiting,
		"username=u,password=Zebra1,remount,uid=1000,move": StateWaiting,
		"username=u,password=a,,remount,uid=1000,move":     StateWaiting,
	} {
		vs := check(o)
		if got := NewReview(vs, accepted).Policy; got != want {
			t.Errorf("%s: %s, want %s (%+v)", o, got, want, vs)
		}
		if kept := KeepAccepted(vs, accepted); (len(kept) == 1) != (want == StateAccepted) {
			t.Errorf("%s: kept %+v", o, kept)
		}
	}
	// Docker still has the volume with the former password: one finding.
	vs := check("username=u,password=other,uid=1000,move", docker.Volume{Name: "s_v", Driver: "local", Options: smb("username=u,password=Zebra1,uid=1000,move")})
	if len(vs) != 1 || NewReview(vs, accepted).Policy != StateAccepted {
		t.Errorf("with the existing volume: %+v", vs)
	}
	// Nothing else is read differently.
	other := []Acceptance{{Setting: Setting{Service: "a", Setting: "devices", Value: "{o: password=x}"}}, {Setting: Setting{Setting: "volumes.v.driver_opts", Value: "{type"}}}
	b, _ := json.Marshal(other)
	if got, err := ReadAcceptances(b); err != nil || !slices.Equal(got, other) {
		t.Errorf("others: %+v, %v", got, err)
	}
}
