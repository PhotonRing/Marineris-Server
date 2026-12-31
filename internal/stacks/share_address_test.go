package stacks

import (
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
)

// The options are as Docker 29.10.2 gives them back: exactly as they were sent.
func TestTheAddressOfAShare(t *testing.T) {
	type o = map[string]string
	nfs := func(options, device string) o { return o{"type": "nfs", "o": options, "device": device} }
	smb := func(options, device string) o { return o{"type": "cifs", "o": options, "device": device} }
	for name, c := range map[string]struct {
		options o
		want    string // "NFS nas:/films", "NFS" without an address, "" for no share
	}{
		"an ordinary volume":        {nil, ""},
		"a folder of the server":    {o{"type": "none", "o": "bind", "device": "/srv"}, ""},
		"memory":                    {o{"type": "tmpfs", "device": "tmpfs"}, ""},
		"NFS":                       {nfs("addr=nas,nfsvers=4,nosuid,nodev", ":/volume1/films"), "NFS nas:/volume1/films"},
		"NFS, typed nfs4":           {o{"type": "nfs4", "o": "addr=192.168.1.10,rw", "device": ":/films"}, "NFS 192.168.1.10:/films"},
		"NFS over IPv6":             {nfs("addr=fd00::10,nfsvers=4", ":/films"), "NFS [fd00::10]:/films"},
		"NFS, addr alone counts":    {nfs("addr=192.168.1.10", "old-nas:/films"), "NFS 192.168.1.10:/films"},
		"NFS without addr":          {nfs("nfsvers=4", "nas:/films"), "NFS"},
		"NFS, two servers":          {nfs("addr=a,addr=b", ":/films"), "NFS"},
		"NFS without a folder":      {nfs("addr=nas", "films"), "NFS"},
		"NFS, a variable left":      {nfs("addr=${NAS}", ":/films"), "NFS"},
		"SMB":                       {smb("username=u,password=p,uid=1000", "//nas/films"), "SMB //nas/films"},
		"SMB, a sub-folder":         {smb("username=u", "//nas.example.com/My films/new/"), "SMB //nas.example.com/My films/new"},
		"SMB, the same server":      {smb("addr=nas,username=u", "//nas/films"), "SMB //nas/films"},
		"SMB, addr alone counts":    {smb("username=u,addr=192.168.1.10", "//nas/films"), "SMB //192.168.1.10/films"},
		"SMB, the same as ip":       {smb("ip=192.168.1.10", "//nas/films"), "SMB //192.168.1.10/films"},
		"SMB, a password with addr": {smb("password=a,,addr=elsewhere,uid=0", "//nas/films"), "SMB //nas/films"},
		"SMB, no options":           {o{"type": "cifs", "device": "//nas/films"}, "SMB //nas/films"},
		"SMB, two servers":          {smb("addr=a,ip=b", "//nas/films"), "SMB"},
		"SMB, another source":       {smb("unc=//other/films", "//nas/films"), "SMB"},
		"SMB, another folder":       {smb("prefixpath=series", "//nas/films"), "SMB"},
		"SMB, in capitals":          {smb("ADDR=other", "//nas/films"), "SMB"},
		"SMB, backslashes":          {smb("", `\\nas\films`), "SMB"},
		"SMB without a share":       {smb("", "//nas"), "SMB"},
		"SMB, an account in it":     {smb("", "//user:secret@nas/films"), "SMB"},
		"SMB, a variable left":      {smb("", "//${NAS}/films"), "SMB"},
	} {
		got := ""
		if s := ShareIn(docker.Volume{Driver: "local", Options: c.options}); s != nil {
			got = string(s.Kind)
			if s.Address != "" {
				got += " " + s.Address
			}
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if s := ShareIn(docker.Volume{Driver: "other", Options: nfs("addr=nas", ":/films")}); s != nil {
		t.Errorf("the options of another driver mean something else: %+v", s)
	}
}

// What the page announces is what goes.
func TestTheVolumesThatGoWithAStack(t *testing.T) {
	s := newTestServer(t)
	s.save("films", dataCompose+"  more: {}\n")
	s.deploy("films")
	s.rename("films", "movies")
	s.deploy("movies")
	s.save("series", byHand) // keeps films_data
	before := s.left()
	going, err := s.m.VolumesToRemove(t.Context(), "movies")
	s.must(err)
	named := map[string]bool{}
	for _, v := range going {
		if !unnamed(v.Name) {
			named[v.Name] = true
		}
	}
	if len(named) != 1 || !named["films_more"] {
		t.Errorf("announced: %+v", going)
	}
	s.down("movies", true)
	left := map[string]bool{}
	for _, name := range s.left() {
		left[name] = true
	}
	for _, name := range before {
		if left[name] == named[name] {
			t.Errorf("%s: announced %t, left %t", name, named[name], left[name])
		}
	}
}
