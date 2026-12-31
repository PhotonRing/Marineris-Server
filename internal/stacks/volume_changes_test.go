package stacks

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
)

// oneVolume is a server with the volume s_v and others.
type oneVolume struct {
	Docker
	volumes []docker.Volume
	err     error
}

func (d oneVolume) Volumes(context.Context) ([]docker.Volume, error) { return d.volumes, d.err }

func declaredWith(t *testing.T, d Docker, compose, env string) []DeclaredVolume {
	t.Helper()
	m := NewManager(t.TempDir(), "", nil, nil, d, "marineris-apps")
	out, err := m.DeclaredVolumes(t.Context(), "s", []byte("services: {a: {image: x}}\nvolumes: "+compose+"\n"), []byte(env))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func nfsVolume(o string) docker.Volume {
	return docker.Volume{Name: "s_v", Driver: "local", Stack: "s", Options: map[string]string{"type": "nfs", "o": o, "device": ":/films"}}
}

// The answers of Docker are those recorded on 29.10.1: "local" for no driver, no
// options as null, and the options given, letter for letter.
func TestAVolumeIsComparedWithItsDeclaration(t *testing.T) {
	t.Parallel()
	plain := docker.Volume{Name: "s_v", Driver: "local", Stack: "s"}
	smb := func(o string) docker.Volume {
		return docker.Volume{Name: "s_v", Driver: "local", Options: map[string]string{"type": "cifs", "o": o, "device": "//nas/films"}}
	}
	const smbFile = "{v: {driver_opts: {type: cifs, device: //nas/films, o: '"
	for name, c := range map[string]struct {
		has     docker.Volume
		file    string
		differs bool
	}{
		"nothing said":                {plain, "{v: }", false},
		"driver local":                {plain, "{v: {driver: local}}", false},
		"empty driver and options":    {plain, "{v: {driver: '', driver_opts: {}}}", false},
		"labels":                      {plain, "{v: {labels: {a: b}}}", false},
		"another driver":              {plain, "{v: {driver: rclone}}", true},
		"the latest of a plugin":      {docker.Volume{Name: "s_v", Driver: "a/b:latest"}, "{v: {driver: a/b}}", false},
		"another version of a plugin": {docker.Volume{Name: "s_v", Driver: "a/b:2"}, "{v: {driver: a/b}}", true},
		"an option added":             {plain, "{v: {driver_opts: {type: tmpfs, device: tmpfs}}}", true},
		"an option removed":           {nfsVolume("addr=nas"), "{v: {driver_opts: {type: nfs, device: ':/films'}}}", true},
		"variables":                   {nfsVolume("addr=nas,ro"), "{v: {driver_opts: {device: ':/films', o: 'addr=${NAS},ro', type: nfs}}}", false},
		"another value of a variable": {nfsVolume("addr=old,ro"), "{v: {driver_opts: {device: ':/films', o: 'addr=${NAS},ro', type: nfs}}}", true},
		"the order of the list":       {nfsVolume("nosuid,addr=nas,ro"), "{v: {driver_opts: {type: nfs, device: ':/films', o: 'ro,addr=nas,nosuid,'}}}", false},
		"the last of two wins":        {nfsVolume("addr=nas,ro,rw"), "{v: {driver_opts: {type: nfs, device: ':/films', o: 'addr=nas,rw,ro'}}}", true},
		"given twice":                 {nfsVolume("vers=3,nfsvers=4"), "{v: {driver_opts: {type: nfs, device: ':/films', o: 'nfsvers=4,vers=3'}}}", true},
		"a password moved":            {smb("password=a,,b,nosuid,username=u"), smbFile + "nosuid,username=u,password=a,,b'}}}", false},
		"another password":            {smb("username=u,password=a,,b"), smbFile + "username=u,password=b,,a'}}}", true},
		"another end of a password":   {smb("username=u,password=a,,b"), smbFile + "username=u,password=a,,c'}}}", true},
		"a path with a comma":         {docker.Volume{Name: "s_v", Driver: "local", Options: map[string]string{"type": "overlay", "o": `lowerdir=/a\,b,x`}}, `{v: {driver_opts: {type: overlay, o: 'lowerdir=/a\,x,b'}}}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := declaredWith(t, oneVolume{volumes: []docker.Volume{{Name: "v", Driver: "other"}, c.has}}, c.file, "NAS=nas")
			if len(got) != 1 || !got[0].Exists || got[0].Differs != c.differs {
				t.Errorf("%+v, want differs %v", got, c.differs)
			}
		})
	}
}

func TestWhatADeclaredVolumeIs(t *testing.T) {
	t.Parallel()
	const share = "driver_opts: {type: cifs, device: //nas/films, o: username=u}"
	for name, c := range map[string]struct {
		has  []docker.Volume
		file string
		want []DeclaredVolume
	}{
		"not created yet":    {nil, "{v: {" + share + "}}", []DeclaredVolume{{Key: "v", Name: "s_v", Wants: SMB}}},
		"external":           {[]docker.Volume{{Name: "v", Driver: "x"}}, "{v: {external: true}}", nil},
		"ordinary to share":  {[]docker.Volume{{Name: "s_v", Driver: "local"}}, "{v: {" + share + "}}", []DeclaredVolume{{Key: "v", Name: "s_v", Exists: true, Differs: true, Wants: SMB}}},
		"share to ordinary":  {[]docker.Volume{nfsVolume("addr=nas")}, "{v: }", []DeclaredVolume{{Key: "v", Name: "s_v", Exists: true, Differs: true, Is: NFS}}},
		"under another name": {[]docker.Volume{{Name: "old_v", Driver: "local", Stack: "old"}}, "{v: {name: old_v, driver: x}}", []DeclaredVolume{{Key: "v", Name: "old_v", Exists: true, Differs: true}}},
		// Only the local driver mounts what these options say: another one's data may be here.
		"options of a share, another driver": {[]docker.Volume{{Name: "s_v", Driver: "x", Options: map[string]string{"type": "nfs"}}}, "{v: }", []DeclaredVolume{{Key: "v", Name: "s_v", Exists: true, Differs: true}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := declaredWith(t, oneVolume{volumes: c.has}, c.file, ""); !slices.Equal(got, c.want) {
				t.Errorf("%+v\nwant %+v", got, c.want)
			}
		})
	}
	m := NewManager(t.TempDir(), "", nil, nil, oneVolume{err: errors.New("no answer")}, "marineris-apps")
	for _, file := range []string{"services: {a: {image: x}}\nvolumes: {v: }\n", "services: ["} {
		if got, err := m.DeclaredVolumes(t.Context(), "s", []byte(file), nil); err == nil {
			t.Errorf("%q: %+v without an error", file, got)
		}
	}
}

// Compose itself runs here: whatever it is asked for, Docker's volumes stay as they are.
func TestNothingReplacesAVolumeThatChanged(t *testing.T) {
	const before = "services: {app: {image: x, volumes: ['data:/data', 'films:/films']}}\nvolumes:\n  data: {}\n  films: {driver_opts: {type: nfs, device: ':/films', o: addr=old}}\n"
	const after = "services: {app: {image: x, volumes: ['data:/data', 'films:/films']}}\nvolumes:\n  data: {driver_opts: {type: tmpfs, device: tmpfs}}\n  films: {driver_opts: {type: nfs, device: ':/films', o: addr=new}}\n"
	replace := func(returning bool) func(*testServer) string {
		return func(s *testServer) string {
			s.must(s.m.ReplaceContainers(s.t.Context(), Definition{Name: "media", Compose: s.stacks["media"].Compose, Returning: returning}, []string{"app"}))
			return "media"
		}
	}
	for name, act := range map[string]func(*testServer) string{
		"deployed": func(s *testServer) string { s.deploy("media"); return "media" },
		"recreated": func(s *testServer) string {
			s.must(s.m.Recreate(s.t.Context(), "media", s.stacks["media"].Compose, nil, nil, []string{"app"}))
			return "media"
		},
		"updated":        replace(false),
		"image returned": replace(true),
		"renamed":        func(s *testServer) string { s.rename("media", "cinema"); s.deploy("cinema"); return "cinema" },
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t)
			s.save("media", before)
			s.deploy("media")
			s.save("media", after)
			stack := act(s)
			got, err := s.m.DeclaredVolumes(t.Context(), stack, s.stacks[stack].Compose, nil)
			s.must(err)
			want := []DeclaredVolume{{Key: "data", Name: "media_data", Exists: true, Differs: true}, {Key: "films", Name: "media_films", Exists: true, Differs: true, Is: NFS, Wants: NFS}}
			if !slices.Equal(got, want) {
				t.Errorf("%+v\nwant %+v", got, want)
			}
		})
	}
}
