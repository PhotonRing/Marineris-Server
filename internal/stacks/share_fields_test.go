package stacks

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Written by hand, in several ways.
const sharesCompose = `services:
  app:
    image: app:1
    volumes:
      - films:/films
      - {type: volume, source: music, target: /music, volume: {nocopy: true}}
  web:
    image: web:1
    volumes: ["films:/srv:ro", "data:/data"]
volumes:
  data: {}
  # On the NAS
  films:
    driver_opts:
      type: nfs
      o: "addr=nas.example.com,rw,nfsvers=4.1,soft,timeo=50" # soft: the player hangs otherwise

      device: ":/volume1/films"
  music:
    driver: local
    driver_opts: {type: nfs, o: 'nosuid,nodev,addr=192.168.1.10,vers=3,nolock,ro', device: "nas:/music"}
  photos:
    driver_opts:
      type: cifs
      o: username=u,password=hunter22
      device: nas/photos
`

func shareNamed(t *testing.T, file, name string) ShareView {
	t.Helper()
	all, err := Shares([]byte(file), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(all, func(s ShareView) bool { return s.Name == name })
	if i < 0 {
		t.Fatalf("no share %q in %+v", name, all)
	}
	return all[i]
}

func TestSharesAreRead(t *testing.T) {
	t.Parallel()
	all, err := Shares([]byte(sharesCompose), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"films NFS nas.example.com /volume1/films 4.1 false soft,timeo=50 true [app web]",
		"music NFS 192.168.1.10 /music 3 true  true [app]",
		"photos SMB    false  false []", // no such address of a share
	}
	var got []string
	for _, s := range all {
		got = append(got, fmt.Sprint(s.Name, " ", s.Kind, " ", s.Server, " ", s.Folder, " ", s.Version, " ", s.ReadOnly, " ", s.Options, " ", s.Editable, " ", s.UsedBy))
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAShareOpensOnlyWhenAllOfItIsUnderstood(t *testing.T) {
	t.Parallel()
	const options = `driver_opts: {type: nfs, o: "%s", device: "%s"}`
	of := func(o, device string) string { return fmt.Sprintf(options, o, device) }
	for decl, want := range map[string]bool{
		of("addr=10.0.0.2", ":/f"):                              true,
		of("addr=fd00::2,nfsvers=4", "[fd00::2]:/f"):            true,
		of("addr=${NAS:-nas},nfsvers=4", ":/${SHARE}/f"):        true,
		of("addr=10.0.0.2,lock,vers=3", ":/f"):                  true,
		of("addr=10.0.0.2,noexec,proto=tcp", ":/my f"):          true,
		"name: films, labels: {a: b}, " + of("addr=n", ":/"):    true,
		`driver_opts: {type: nfs4, o: "addr=n", device: ":/f"}`: true,

		of("nfsvers=4", "10.0.0.2:/f"):                                  false, // Docker needs addr
		of("addr=n", "/f"):                                              false,
		of("addr=n", ":f"):                                              false,
		of("addr=n,vers=2", ":/f"):                                      false,
		of("addr=n,vers=4,nfsvers=3", ":/f"):                            false,
		of("addr=n,vers=4,minorversion=1", ":/f"):                       false,
		of("addr=n,ro,rw", ":/f"):                                       false,
		of("addr=n,addr=m", ":/f"):                                      false,
		of("addr=n, soft", ":/f"):                                       false,
		of("addr=n,dev", ":/f"):                                         false,
		of("addr=n,${MORE}", ":/f"):                                     false,
		of("addr=n,timeo=${T:-5,ro}", ":/f"):                            false,
		of("addr=${NAS:-a,ro}", ":/f"):                                  false,
		of("addr=n,password=hunter22", ":/f"):                           false,
		of("addr=n,rslave", ":/f"):                                      false,
		of("addr=n", ":/a,b"):                                           false,
		"driver: other, " + of("addr=n", ":/f"):                         false,
		"external: true, " + of("addr=n", ":/f"):                        false,
		`driver_opts: &o {type: nfs, o: "addr=n", device: ":/f"}`:       false,
		`driver_opts: {type: nfs, o: "addr=n", device: ":/f", more: x}`: false,
	} {
		file := "services: {a: {image: x}}\nvolumes:\n  s: {" + decl + "}\n"
		s := shareNamed(t, file, "s")
		if s.Editable != want {
			t.Errorf("%s: editable %v", decl, s.Editable)
		}
		if !want && s.Share != (Share{Name: "s", Kind: NFS}) {
			t.Errorf("%s: tells %+v", decl, s.Share)
		}
	}
	// Written once for several volumes: a change here would change the others.
	s := shareNamed(t, "x-v: &v\n  s: {driver_opts: {type: nfs, o: addr=n, device: ':/f'}}\nservices: {a: {image: x}}\nvolumes: *v\n", "s")
	if s.Editable {
		t.Error("a list of volumes written elsewhere is editable")
	}
}

func edited(t *testing.T, file string, sent ...Share) string {
	t.Helper()
	out, _, err := EditService([]byte(file), nil, "app", ServiceEdit{Shares: &sent})
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestAChangeOfAShareWritesOnlyThat(t *testing.T) {
	t.Parallel()
	const films, music = "addr=nas.example.com,rw,nfsvers=4.1,soft,timeo=50", "nosuid,nodev,addr=192.168.1.10,vers=3,nolock,ro"
	for _, c := range []struct {
		name, share string
		change      func(*Share)
		old, next   string
	}{
		{"nothing", "films", func(*Share) {}, "", ""},
		{"spaces only", "films", func(s *Share) { s.Options = " soft, timeo=50 ," }, "", ""},
		{"server", "films", func(s *Share) { s.Server = "10.0.0.2" }, films, "addr=10.0.0.2,rw,nfsvers=4.1,soft,timeo=50,nosuid,nodev"},
		{"read-only", "films", func(s *Share) { s.ReadOnly = true }, films, "addr=nas.example.com,ro,nfsvers=4.1,soft,timeo=50,nosuid,nodev"},
		{"options", "films", func(s *Share) { s.Options = "timeo=50,noexec" }, films, "addr=nas.example.com,rw,nfsvers=4.1,nosuid,nodev,timeo=50,noexec"},
		{"version 3", "films", func(s *Share) { s.Version = "3" }, films, "addr=nas.example.com,rw,nfsvers=3,soft,timeo=50,nosuid,nodev,nolock"},
		{"folder", "music", func(s *Share) { s.Folder = "/more" }, "nas:/music", "nas:/more"},
		{"writable", "music", func(s *Share) { s.ReadOnly = false }, music, "nosuid,nodev,addr=192.168.1.10,vers=3,nolock"},
		{"version 4", "music", func(s *Share) { s.Version = "4" }, music, "nosuid,nodev,addr=192.168.1.10,vers=4,ro"},
	} {
		s := shareNamed(t, sharesCompose, c.share).Share
		c.change(&s)
		want := strings.Replace(sharesCompose, c.old, c.next, 1)
		if got := edited(t, sharesCompose, s); got != want {
			t.Errorf("%s:\n%s", c.name, got)
		}
	}
	// The kernel's name for version 4 says it alone, and Docker looks up no name for it.
	file := "services: {app: {image: x}}\nvolumes:\n  s: {driver_opts: {type: nfs4, o: \"addr=10.0.0.2\", device: \":/f\"}}\n"
	s := shareNamed(t, file, "s").Share
	s.Server = "nas"
	if got := edited(t, file, s); !strings.Contains(got, `{type: nfs, o: "addr=nas,nfsvers=4,nosuid,nodev", device: ":/f"}`) {
		t.Errorf("nfs4: %s", got)
	}
}

func TestANewShare(t *testing.T) {
	t.Parallel()
	films := Share{Name: "films", Kind: NFS, New: true, Server: " nas ", Folder: "/films", Version: "4", ReadOnly: true, Options: "soft, timeo=50"}
	old := Share{Name: "old", Kind: NFS, New: true, Server: "10.0.0.2", Folder: "/a b", Version: "3"}
	mounts := []Mount{{Type: MountVolume, Source: "films", Target: "/films"}}
	const file = "services:\n  app:\n    image: x\n"
	out, _, err := EditService([]byte(file), nil, "app", ServiceEdit{Mounts: &mounts, Shares: &[]Share{films, old}})
	if err != nil {
		t.Fatal(err)
	}
	const want = `services:
  app:
    image: x
    volumes:
      - films:/films
volumes:
  films:
    driver: local
    driver_opts:
      type: nfs
      o: "addr=nas,nfsvers=4,ro,nosuid,nodev,soft,timeo=50"
      device: ":/films"
  old:
    driver: local
    driver_opts:
      type: nfs
      o: "addr=10.0.0.2,nfsvers=3,nosuid,nodev,nolock"
      device: ":/a b"
`
	if string(out) != want {
		t.Fatalf("got\n%s", out)
	}
	// What was sent is what opens again.
	films.New, films.Editable, films.Server, films.Options = false, true, "nas", "soft,timeo=50"
	if got := shareNamed(t, want, "films"); got.Share != films || !slices.Equal(got.UsedBy, []string{"app"}) {
		t.Errorf("opened again: %+v", got)
	}
	if got := edited(t, want, films); got != want {
		t.Errorf("saved again:\n%s", got)
	}
}

func TestARefusedShareNamesItsField(t *testing.T) {
	t.Parallel()
	good := Share{Name: "new", Kind: NFS, New: true, Server: "nas", Folder: "/f", Version: "4"}
	for name, c := range map[string]struct {
		change func(*Share)
		field  string
	}{
		"declared already":       {func(s *Share) { s.Name = "data" }, "name"},
		"a share already":        {func(s *Share) { s.Name = "films" }, "name"},
		"no name":                {func(s *Share) { s.Name = "" }, "name"},
		"unknown":                {func(s *Share) { s.New = false }, "name"},
		"not for the form":       {func(s *Share) { s.New, s.Name, s.Kind = false, "photos", SMB }, "name"},
		"another kind":           {func(s *Share) { s.New, s.Name, s.Kind = false, "films", SMB }, "kind"},
		"kind":                   {func(s *Share) { s.Kind = "CIFS" }, "kind"},
		"no server":              {func(s *Share) { s.Server = " " }, "server"},
		"server and folder":      {func(s *Share) { s.Server = "nas:/films" }, "server"},
		"server, comma":          {func(s *Share) { s.Server = "nas,ro" }, "server"},
		"server, address":        {func(s *Share) { s.Server = "nfs://nas" }, "server"},
		"server, hidden comma":   {func(s *Share) { s.Server = "${NAS:-a,b}" }, "server"},
		"relative folder":        {func(s *Share) { s.Folder = "films" }, "folder"},
		"folder, comma":          {func(s *Share) { s.Folder = "/a,b" }, "folder"},
		"folder, new line":       {func(s *Share) { s.Folder = "/a\nb" }, "folder"},
		"no version":             {func(s *Share) { s.Version = "" }, "version"},
		"version":                {func(s *Share) { s.Version = "2" }, "version"},
		"option of a field":      {func(s *Share) { s.Options = "soft,addr=10.0.0.3" }, "options"},
		"version as an option":   {func(s *Share) { s.Options = "NFSVERS=3" }, "options"},
		"read-only as an option": {func(s *Share) { s.Options = "ro" }, "options"},
		"what Marineris adds":    {func(s *Share) { s.Options = "suid" }, "options"},
		"a folder of the host":   {func(s *Share) { s.Options = "bind" }, "options"},
		"password":               {func(s *Share) { s.Options = "soft,Password=hunter22" }, "options"},
		"file of credentials":    {func(s *Share) { s.Options = "credentials=/root/hunter22" }, "options"},
		"not an option":          {func(s *Share) { s.Options = "soft hunter22" }, "options"},
		"a variable as options":  {func(s *Share) { s.Options = "${MORE}" }, "options"},
	} {
		s := good
		c.change(&s)
		_, _, err := EditService([]byte(sharesCompose), nil, "app", ServiceEdit{Shares: &[]Share{good, s}})
		if s.Name == good.Name { // alone, or it is given twice
			_, _, err = EditService([]byte(sharesCompose), nil, "app", ServiceEdit{Shares: &[]Share{s}})
		}
		var refused *FieldError
		if !errors.As(err, &refused) || !strings.HasSuffix(refused.Field, "."+c.field) || strings.Contains(refused.Message, "hunter") {
			t.Errorf("%s: %v (%+v), want the field %s", name, err, refused, c.field)
		}
	}
	_, _, err := EditService([]byte(sharesCompose), nil, "app", ServiceEdit{Shares: &[]Share{good, good}})
	var refused *FieldError
	if !errors.As(err, &refused) || refused.Field != "shares.1.name" {
		t.Errorf("given twice: %v", err)
	}
}
