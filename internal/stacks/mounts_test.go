package stacks

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// mountsOf reads the mounts of the first service of a file.
func mountsOf(t *testing.T, compose string) []Mount {
	t.Helper()
	svcs, err := Services([]byte(compose))
	if err != nil {
		t.Fatal(err)
	}
	return svcs[0].Mounts
}

func editMountsOf(compose, service string, change func([]Mount) []Mount) (string, error) {
	svcs, err := Services([]byte(compose))
	if err != nil {
		return "", err
	}
	for _, s := range svcs {
		if s.Name == service {
			mounts := change(s.Mounts)
			out, err := EditService([]byte(compose), service, ServiceEdit{Mounts: &mounts})
			return string(out), err
		}
	}
	return "", errors.New("no such service")
}

func TestEveryMountIsRead(t *testing.T) {
	volume := func(source, target string) Mount { return Mount{Type: "volume", Source: source, Target: target} }
	bind := func(source, target string) Mount { return Mount{Type: "bind", Source: source, Target: target} }
	edited := func(m Mount) Mount { m.Editable = true; return m }
	readOnly := func(m Mount) Mount { m.ReadOnly = true; return m }
	kept := func(m Mount, text string) Mount { m.Text = text; return m }
	for entry, want := range map[string]Mount{
		"data:/data":           edited(volume("data", "/data")),
		"data:/data:ro":        edited(readOnly(volume("data", "/data"))),
		"data:/data:rw":        edited(volume("data", "/data")),
		`"data:/data"`:         edited(volume("data", "/data")),
		"/cache":               edited(volume("", "/cache")),
		"/srv/media:/media:ro": edited(readOnly(bind("/srv/media", "/media"))),
		"./data:/data":         edited(bind("./data", "/data")),
		".:/app":               edited(bind(".", "/app")),
		"/srv/${USER}/x:/data": edited(bind("/srv/${USER}/x", "/data")),
		"/srv/${U:-me}:/data":  edited(bind("/srv/${U:-me}", "/data")),
		"data:/data:z":         kept(volume("data", "/data"), "data:/data:z"),
		"/srv/a:/a:ro,z":       kept(readOnly(bind("/srv/a", "/a")), "/srv/a:/a:ro,z"),
		"data:/data:nocopy":    kept(volume("data", "/data"), "data:/data:nocopy"),
		"/mnt:/mnt:rslave":     kept(bind("/mnt", "/mnt"), "/mnt:/mnt:rslave"),
		"data:/data:unheard":   kept(volume("data", "/data"), "data:/data:unheard"),
		"data:/data:${MODE}":   kept(volume("data", "/data"), "data:/data:${MODE}"),
		"${DATA:-/srv}:/data":  kept(Mount{Type: "other", Source: "${DATA:-/srv}", Target: "/data"}, "${DATA:-/srv}:/data"),
		"$DATA:/data":          kept(Mount{Type: "other", Source: "$DATA", Target: "/data"}, "$DATA:/data"),
		"data-${ENV}:/data":    kept(volume("data-${ENV}", "/data"), "data-${ENV}:/data"),
		"data:${TARGET}":       kept(volume("data", "${TARGET}"), "data:${TARGET}"),
		"~/films:/films":       kept(bind("~/films", "/films"), "~/films:/films"),
		"a:/data":              kept(volume("", "a:/data"), "a:/data"), // a Windows drive, for Compose
		"/a:/b:/c:/d":          kept(Mount{Type: "other", Source: "/a", Target: "/b"}, "/a:/b:/c:/d"),
		"42":                   kept(Mount{Type: "other"}, "42"),
		"[a, b]":               kept(Mount{Type: "other"}, "[a, b]"),
		"{type: volume, source: data, target: /data}":                       edited(volume("data", "/data")),
		"{type: volume, target: /data}":                                     edited(volume("", "/data")),
		"{type: bind, source: ./d, target: /data, read_only: true}":         edited(readOnly(bind("./d", "/data"))),
		"{type: bind, source: ./d, target: /data, read_only: false}":        edited(bind("./d", "/data")),
		"{type: bind, source: '${DATA:-/srv}', target: /data}":              edited(bind("${DATA:-/srv}", "/data")),
		"{type: bind, source: ./d, target: /data, read_only: '${RO}'}":      kept(bind("./d", "/data"), "{type: bind, source: ./d, target: /data, read_only: '${RO}'}"),
		"{type: bind, source: /m, target: /m, bind: {propagation: rslave}}": kept(bind("/m", "/m"), "{type: bind, source: /m, target: /m, bind: {propagation: rslave}}"),
		"{type: volume, source: data, target: /data, volume: {subpath: x}}": kept(volume("data", "/data"), "{type: volume, source: data, target: /data, volume: {subpath: x}}"),
		"{type: volume, source: data, target: /data, x-note: hi}":           kept(volume("data", "/data"), "{type: volume, source: data, target: /data, x-note: hi}"),
		"{type: volume, target: /data, read_only: true}":                    kept(readOnly(volume("", "/data")), "{type: volume, target: /data, read_only: true}"),
		"{type: tmpfs, target: /tmp, tmpfs: {size: 64m}}":                   kept(Mount{Type: "tmpfs", Target: "/tmp"}, "{type: tmpfs, target: /tmp, tmpfs: {size: 64m}}"),
		"{type: image, source: alpine, target: /alpine}":                    kept(Mount{Type: "other", Source: "alpine", Target: "/alpine"}, "{type: image, source: alpine, target: /alpine}"),
		"{source: data, target: /data}":                                     kept(Mount{Type: "other", Source: "data", Target: "/data"}, "{source: data, target: /data}"),
	} {
		want.ID = "volumes/0"
		got := mountsOf(t, "services:\n  a:\n    volumes:\n      - "+entry+"\n")
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s:\n got %+v\nwant %+v", entry, got, want)
		}
	}
}

func TestMountsWrittenInAllPlaces(t *testing.T) {
	for name, tc := range map[string]struct {
		compose string
		want    []string // ID type target
	}{
		"the tmpfs key, a list":   {"services:\n  a:\n    tmpfs:\n      - /run:size=64m,ro\n      - /tmp\n    volumes: [/x]\n", []string{"volumes/0 volume /x", "tmpfs/0 tmpfs /run", "tmpfs/1 tmpfs /tmp"}},
		"the tmpfs key, a text":   {"services:\n  a:\n    tmpfs: /run\n", []string{"tmpfs/0 tmpfs /run"}},
		"an alias to a list":      {"x-v: &v [data:/d, /e]\nservices:\n  a:\n    volumes: *v\n", []string{"volumes/0 volume /d", "volumes/1 volume /e"}},
		"an alias to an entry":    {"x-v: &v data:/d\nservices:\n  a:\n    volumes:\n      - *v\n", []string{"volumes/0 volume /d"}},
		"a merged service":        {"x-v: &v\n  volumes: [data:/d]\nservices:\n  a:\n    <<: *v\n", []string{"volumes/0 volume /d"}},
		"several merged":          {"x-u: &u {image: x}\nx-v: &v\n  volumes: [data:/d]\nservices:\n  a:\n    <<: [*u, *v]\n", []string{"volumes/0 volume /d"}},
		"its own over a merged":   {"x-v: &v\n  volumes: [data:/d]\nservices:\n  a:\n    <<: *v\n    volumes: [/e]\n", []string{"volumes/0 volume /e"}},
		"an alias as a service":   {"x-v: &v\n  volumes: [data:/d]\nservices:\n  a: *v\n", []string{"volumes/0 volume /d"}},
		"a merge that never ends": {"services:\n  a: &a\n    <<: *a\n", nil},
		"no list":                 {"services:\n  a:\n    volumes:\n    tmpfs:\n", nil},
	} {
		var got []string
		for _, m := range mountsOf(t, tc.compose) {
			got = append(got, m.ID+" "+m.Type+" "+m.Target)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	if m := mountsOf(t, "services:\n  a:\n    tmpfs: /run:size=64m,ro\n")[0]; !m.ReadOnly || m.Editable || m.Text != "/run:size=64m,ro" {
		t.Errorf("tmpfs entry: %+v", m)
	}
}

// at changes the mount at an index.
func at(i int, change func(*Mount)) func([]Mount) []Mount {
	return func(ms []Mount) []Mount { change(&ms[i]); return ms }
}

func without(i int) func([]Mount) []Mount {
	return func(ms []Mount) []Mount { return append(ms[:i:i], ms[i+1:]...) }
}

func adding(m Mount) func([]Mount) []Mount {
	return func(ms []Mount) []Mount { return append(ms, m) }
}

// What changes in the file is what was asked for, to the character.
func TestAMountIsChangedInItsPlace(t *testing.T) {
	const file = `# My films

services:
  app:
    image:   app:1     # pinned

    environment:
    - B=2   # a list, its own way
    - "A=1"
    volumes:
    # The configuration
    - 'config:/config'   # small

    - /srv/a:/a:ro,z     # SELinux
    - type: bind         # long
      source: ./data
      target: /data
      read_only: true
    - {type: volume, source: config, target: /b, volume: {nocopy: true}}

    tmpfs:
      - /run:size=64m
      - /tmp
  other:
    image: "x"
    volumes: [ config:/config ]

volumes:
    config:
`
	readOnly := func(m *Mount) { m.ReadOnly = !m.ReadOnly }
	replace := func(pairs ...string) string { return strings.NewReplacer(pairs...).Replace(file) }
	for name, tc := range map[string]struct {
		change func([]Mount) []Mount
		want   string
	}{
		"nothing":                {func(ms []Mount) []Mount { return ms }, file},
		"a short one":            {at(0, readOnly), replace("'config:/config'   # small", "'config:/config:ro' # small")},
		"a long one stays long":  {at(2, readOnly), replace("      target: /data\n      read_only: true\n", "      target: /data\n")},
		"its folder":             {at(2, func(m *Mount) { m.Source = "./films" }), replace("source: ./data", "source: ./films")},
		"a short one goes long":  {at(0, func(m *Mount) { m.Type, m.Source = "bind", "${FILMS:-/srv/films}" }), replace("- 'config:/config'   # small", "- type: bind # small\n      source: ${FILMS:-/srv/films}\n      target: /config")},
		"one is removed":         {without(0), replace("    # The configuration\n    - 'config:/config'   # small\n\n", "\n")},
		"an unknown one removed": {without(1), replace("\n    - /srv/a:/a:ro,z     # SELinux\n", "")},
		"of the tmpfs key":       {without(4), replace("      - /run:size=64m\n", "")},
		"one is added":           {adding(Mount{Type: "volume", Source: "config", Target: "/new"}), replace("volume: {nocopy: true}}\n", "volume: {nocopy: true}}\n    - config:/new\n")},
		"with a new volume":      {adding(Mount{Type: "volume", Source: "more", Target: "/new"}), replace("volume: {nocopy: true}}\n", "volume: {nocopy: true}}\n    - more:/new\n", "    config:\n", "    config:\n    more: {}\n")},
		"of one letter":          {adding(Mount{Type: "volume", Source: "m", Target: "/new"}), replace("volume: {nocopy: true}}\n", "volume: {nocopy: true}}\n    - type: volume\n      source: m\n      target: /new\n", "    config:\n", "    config:\n    m: {}\n")},
	} {
		got, err := editMountsOf(file, "app", tc.change)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if got != tc.want {
			t.Errorf("%s: got\n%s", name, got)
		}
	}
}

// Lists that several services share: only the service that is edited changes.
func TestAMountOfAnotherServiceDoesNotChange(t *testing.T) {
	for name, compose := range map[string]string{
		"an alias to a common list":      "x-v: &v\n  - data:/d\n  - /e:/e:z\nservices:\n  a:\n    image: x\n    volumes: *v\n  b:\n    image: x\n    volumes: *v\nvolumes: {data: {}}\n",
		"an alias to its list":           "services:\n  a:\n    image: x\n    volumes: &v\n      - data:/d\n      - /e:/e:z\n  b:\n    image: x\n    volumes: *v\nvolumes: {data: {}}\n",
		"an alias to its entries":        "services:\n  a:\n    image: x\n    volumes:\n      - &d data:/d\n      - &e /e:/e:z\n  b:\n    image: x\n    volumes: [*d, *e]\nvolumes: {data: {}}\n",
		"a merge of a common part":       "x-c: &c\n  image: x\n  volumes:\n    - data:/d\n    - /e:/e:z\nservices:\n  a:\n    <<: *c\n  b:\n    <<: *c\nvolumes: {data: {}}\n",
		"a merge of the service":         "services:\n  a: &a\n    image: x\n    volumes:\n      - data:/d\n      - /e:/e:z\n  b:\n    <<: *a\nvolumes: {data: {}}\n",
		"a merge of one that merges":     "x-c: &c\n  image: x\n  volumes:\n    - data:/d\n    - /e:/e:z\nservices:\n  a: &a\n    <<: *c\n  b:\n    <<: *a\nvolumes: {data: {}}\n",
		"the same service":               "services:\n  a: &a\n    image: x\n    volumes:\n      - data:/d\n      - /e:/e:z\n  b: *a\nvolumes: {data: {}}\n",
		"an alias as the edited service": "x-a: &a\n  image: x\n  volumes:\n    - data:/d\n    - /e:/e:z\nservices:\n  a: *a\n  b: *a\nvolumes: {data: {}}\n",
	} {
		before := texts(t, compose)
		for edit, change := range map[string]func([]Mount) []Mount{
			"changed": at(0, func(m *Mount) { m.Target = "/new" }),
			"removed": without(1),
			"added":   adding(Mount{Type: "volume", Target: "/new"}),
			"emptied": func([]Mount) []Mount { return nil },
		} {
			out, err := editMountsOf(compose, "a", change)
			if err != nil {
				t.Errorf("%s, %s: %v", name, edit, err)
				continue
			}
			after := texts(t, out)
			want := map[string]string{"changed": "/new /e", "removed": "/d", "added": "/d /e /new", "emptied": ""}[edit]
			if after["b"] != before["b"] || after["a"] != want {
				t.Errorf("%s, %s: a %q, b %q in\n%s", name, edit, after["a"], after["b"], out)
			}
			if _, _, err := manager(t).Load(context.Background(), "s", []byte(out), nil); err != nil {
				t.Errorf("%s, %s: %v in\n%s", name, edit, err, out)
			}
		}
	}
}

// texts gives the targets of each service.
func texts(t *testing.T, compose string) map[string]string {
	t.Helper()
	svcs, err := Services([]byte(compose))
	if err != nil {
		t.Fatalf("%v in\n%s", err, compose)
	}
	out := map[string]string{}
	for _, s := range svcs {
		var targets []string
		for _, m := range s.Mounts {
			targets = append(targets, m.Target)
		}
		out[s.Name] = strings.Join(targets, " ")
	}
	return out
}

func TestMountsRefused(t *testing.T) {
	const file = "services:\n  app:\n    image: x\n    volumes:\n      - data:/data\n      - /srv/a:/a:z\n    tmpfs: /run\nvolumes: {data: {}}\n"
	for name, tc := range map[string]struct {
		change func([]Mount) []Mount
		field  string
	}{
		"an unknown one changed":  {at(1, func(m *Mount) { m.Target = "/b" }), "mounts.1"},
		"said to be editable":     {at(1, func(m *Mount) { m.Editable, m.Text, m.ReadOnly = true, "", true }), "mounts.1"},
		"of the tmpfs key":        {at(2, func(m *Mount) { m.Target = "/b" }), "mounts.2"},
		"one the file has not":    {at(0, func(m *Mount) { m.ID = "volumes/9" }), "mounts.0"},
		"the same twice":          {at(1, func(m *Mount) { m.ID = "volumes/0" }), "mounts.1"},
		"relative target":         {at(0, func(m *Mount) { m.Target = "data" }), "mounts.0.target"},
		"options in the target":   {at(0, func(m *Mount) { m.Target = "/data:z" }), "mounts.0.target"},
		"bad volume name":         {at(0, func(m *Mount) { m.Source = "../etc" }), "mounts.0.source"},
		"a new one, no path":      {adding(Mount{Type: "bind", Source: "etc", Target: "/x"}), "mounts.3.source"},
		"options in the source":   {adding(Mount{Type: "bind", Source: "/srv/a:/etc", Target: "/x"}), "mounts.3.source"},
		"a new line":              {adding(Mount{Type: "bind", Source: "/srv/a\nb", Target: "/x"}), "mounts.3.source"},
		"an unknown type":         {adding(Mount{Type: "other", Source: "x", Target: "/x"}), "mounts.3.type"},
		"read-only and anonymous": {adding(Mount{Type: "volume", Target: "/x", ReadOnly: true}), "mounts.3.read_only"},
	} {
		_, err := editMountsOf(file, "app", tc.change)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != tc.field {
			t.Errorf("%s: %v (%+v)", name, err, fe)
		}
	}
}

// Fields sent as they are in the file, as the page does, are not written again.
func TestUnchangedFieldsAreNotWritten(t *testing.T) {
	const file = "x-env: &env {A: 1}\nservices:\n  app:\n    image: 'x'\n    environment: # which\n      - TZ=UTC # here\n    ports: ['80:80']\n    networks:\n    - default\n    labels: [a=b]\n    volumes: [data:/data]\n  shared:\n    image: x\n    environment: *env\nvolumes: {data: }\n"
	svcs, err := Services([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range svcs {
		out, err := EditService([]byte(file), s.Name, ServiceEdit{Image: &s.Image, Restart: &s.Restart, Environment: &s.Environment, Mounts: &s.Mounts, Labels: &s.Labels, Ports: &s.Ports, Networks: &s.Networks})
		if err != nil || string(out) != file {
			t.Errorf("%s: %v\n%s", s.Name, err, out)
		}
	}
}

// Aliases that would grow without end are refused, not written out.
func TestAliasesDoNotGrowWithoutEnd(t *testing.T) {
	var b strings.Builder
	b.WriteString("x-0: &x0 [/a, /b]\n")
	b.WriteString("services:\n  a:\n    image: x\n    volumes: &v\n      - &l0 {k: [1, 2, 3, 4, 5, 6, 7, 8, 9]}\n")
	for i := 1; i < 12; i++ {
		prev := "*l" + string(rune('a'+i-2))
		if i == 1 {
			prev = "*l0"
		}
		b.WriteString("      - &l" + string(rune('a'+i-1)) + " [" + strings.TrimSuffix(strings.Repeat(prev+", ", 9), ", ") + "]\n")
	}
	b.WriteString("  b:\n    image: x\n    volumes: *v\n")
	if _, err := editMountsOf(b.String(), "a", func([]Mount) []Mount { return nil }); err == nil {
		t.Fatal("accepted")
	}
	if _, err := editMountsOf("services:\n  a:\n    volumes: &v\n      - /a\n      - *v\n  b:\n    volumes: *v\n", "a", without(0)); err == nil {
		t.Fatal("a list that holds itself: accepted")
	}
}
