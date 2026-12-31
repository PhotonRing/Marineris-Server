package stacks

import (
	"errors"
	"strings"
	"testing"
)

// The disks mounted later in a host folder, and one folder of a volume.

func TestLaterDisksAndSubFoldersAreRead(t *testing.T) {
	follows := Mount{Type: "bind", Source: "/mnt", Target: "/m", LaterDisks: true, Editable: true}
	readOnly := follows
	readOnly.ReadOnly = true
	part := func(folder string) Mount {
		return Mount{Type: "volume", Source: "data", Target: "/d", SubFolder: folder, Editable: true}
	}
	for entry, want := range map[string]Mount{
		"/mnt:/m:rslave":    follows,
		"/mnt:/m:rw,rslave": follows,
		"/mnt:/m:rslave,rw": follows,
		"/mnt:/m:ro,rslave": readOnly,
		"/mnt:/m:rslave,ro": readOnly,
		"{type: bind, source: /mnt, target: /m, bind: {propagation: rslave}}":                  follows,
		"{type: bind, source: /mnt, target: /m, read_only: true, bind: {propagation: rslave}}": readOnly,
		"{type: volume, source: data, target: /d, volume: {subpath: films}}":                   part("films"),
		"{type: volume, source: data, target: /d, volume: {subpath: ./a/b..c/}}":               part("./a/b..c/"),
		"{type: volume, source: data, target: /d, volume: {subpath: '${SUB}/a'}}":              part("${SUB}/a"),
	} {
		want.ID = "volumes/0"
		if got := mountsOf(t, "services:\n  a:\n    volumes:\n      - "+entry+"\n"); len(got) != 1 || got[0] != want {
			t.Errorf("%s:\n got %+v\nwant %+v", entry, got, want)
		}
	}
	for _, entry := range []string{
		"/mnt:/m:slave", "/mnt:/m:shared", "/mnt:/m:rshared", "/mnt:/m:rprivate", "/mnt:/m:rslave,z", "/mnt:/m:rslave,rshared", "data:/d:rslave",
		"{type: bind, source: /mnt, target: /m, bind: {propagation: slave}}",
		"{type: bind, source: /mnt, target: /m, bind: {propagation: rshared}}",
		"{type: bind, source: /mnt, target: /m, bind: {propagation: '${P}'}}",
		"{type: bind, source: /mnt, target: /m, bind: {propagation: rslave, selinux: z}}",
		"{type: bind, source: /mnt, target: /m, bind: {}}",
		"{type: bind, source: /mnt, target: /m, bind: rslave}",
		"{type: bind, source: /mnt, target: /m, volume: {subpath: a}}",
		"{type: volume, source: data, target: /d, bind: {propagation: rslave}}",
		"{type: volume, source: data, target: /d, volume: {subpath: a, nocopy: true}}",
		"{type: volume, source: data, target: /d, volume: {subpath: ''}}",
		"{type: volume, source: data, target: /d, volume: {subpath: [a]}}",
		"{type: volume, source: data, target: /d, volume: {subpath: ../a}}",
		"{type: volume, source: data, target: /d, volume: {subpath: /a}}",
		"{type: volume, target: /d, volume: {subpath: a}}",
	} {
		if got := mountsOf(t, "services:\n  a:\n    volumes:\n      - "+entry+"\n"); len(got) != 1 || got[0].Editable || got[0].Text == "" {
			t.Errorf("%s: %+v", entry, got)
		}
	}
}

func TestLaterDisksAndSubFoldersAreWritten(t *testing.T) {
	const file = `x-part: &part {subpath: a}
services:
  app:
    image: x
    volumes:
    - /mnt:/m:ro   # disks
    - type: bind
      source: /srv/a
      target: /a
      bind:
        propagation: rslave   # later ones
    - data:/d      # all of it
    - type: volume
      source: data
      target: /p
      volume: *part
    - {type: volume, source: data, target: /q, volume: {subpath: "b"}}
  other:
    image: x
    volumes:
    - {type: volume, source: data, target: /p, volume: *part}
volumes:
  data: {}
`
	follow := func(on bool) func(*Mount) { return func(m *Mount) { m.LaterDisks = on } }
	folder := func(name string) func(*Mount) { return func(m *Mount) { m.SubFolder = name } }
	for name, tc := range map[string]struct {
		change   func([]Mount) []Mount
		from, to string
	}{
		"followed":                {at(0, follow(true)), "- /mnt:/m:ro   # disks", "- /mnt:/m:ro,rslave # disks"},
		"no longer":               {at(1, follow(false)), "      bind:\n        propagation: rslave   # later ones\n", ""},
		"a change beside it":      {at(1, func(m *Mount) { m.Source = "/srv/b" }), "source: /srv/a", "source: /srv/b"},
		"a new one":               {adding(Mount{Type: "bind", Source: "/media", Target: "/n", LaterDisks: true}), "volume: {subpath: \"b\"}}\n", "volume: {subpath: \"b\"}}\n    - /media:/n:rslave\n"},
		"a folder of a short one": {at(2, folder("films")), "- data:/d      # all of it", "- type: volume # all of it\n      source: data\n      target: /d\n      volume:\n        subpath: films"},
		"like a number":           {at(2, folder(" 42 ")), "- data:/d      # all of it", "- type: volume # all of it\n      source: data\n      target: /d\n      volume:\n        subpath: \"42\""},
		"written elsewhere":       {at(3, folder("c")), "      volume: *part\n", "      volume: {subpath: c}\n"},
		"another":                 {at(4, folder("c/d")), `{subpath: "b"}`, `{subpath: "c/d"}`},
		"all of it again":         {at(4, folder("")), `, volume: {subpath: "b"}`, ""},
		"a folder of the host":    {at(4, func(m *Mount) { m.Type, m.Source, m.SubFolder, m.LaterDisks = "bind", "/srv/q", "", true }), `{type: volume, source: data, target: /q, volume: {subpath: "b"}}`, `{type: bind, source: /srv/q, target: /q, bind: {propagation: rslave}}`},
		"a new volume's":          {adding(Mount{Type: "volume", Source: "more", Target: "/n", SubFolder: "in"}), "volume: {subpath: \"b\"}}\n  other", "volume: {subpath: \"b\"}}\n    - type: volume\n      source: more\n      target: /n\n      volume:\n        subpath: in\n  other"},
	} {
		want := replaceOnce(t, file, tc.from, tc.to)
		if name == "a new volume's" {
			want += "  more: {}\n"
		}
		got, err := editMountsOf(file, "app", tc.change)
		if err != nil || got != want {
			t.Errorf("%s: %v, got\n%s", name, err, got)
			continue
		}
		if _, _, err := manager(t).Load(t.Context(), "s", []byte(got), nil); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLaterDisksAndSubFoldersRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		mount Mount
		field string
	}{
		"disks of a volume":        {Mount{Type: "volume", Source: "data", LaterDisks: true}, "later_disks"},
		"folder of a host folder":  {Mount{Type: "bind", Source: "/srv", SubFolder: "a"}, "sub_folder"},
		"folder of an anonymous":   {Mount{Type: "volume", SubFolder: "a"}, "sub_folder"},
		"absolute":                 {Mount{Type: "volume", Source: "data", SubFolder: "/a"}, "sub_folder"},
		"above":                    {Mount{Type: "volume", Source: "data", SubFolder: ".."}, "sub_folder"},
		"above, further":           {Mount{Type: "volume", Source: "data", SubFolder: "a/../../b"}, "sub_folder"},
		"above, after a variable":  {Mount{Type: "volume", Source: "data", SubFolder: "${A}/../b"}, "sub_folder"},
		"above, with a variable":   {Mount{Type: "volume", Source: "data", SubFolder: "..${A}/b"}, "sub_folder"},
		"a new line in the folder": {Mount{Type: "volume", Source: "data", SubFolder: "a\nb"}, "sub_folder"},
	} {
		tc.mount.Target = "/x"
		_, err := editMountsOf("services:\n  app:\n    image: x\n", "app", adding(tc.mount))
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != "mounts.0."+tc.field {
			t.Errorf("%s: %v (%+v)", name, err, fe)
		}
	}
}

func replaceOnce(t *testing.T, text, from, to string) string {
	t.Helper()
	if strings.Count(text, from) != 1 {
		t.Fatalf("%q is %d times in the file", from, strings.Count(text, from))
	}
	return strings.Replace(text, from, to, 1)
}
