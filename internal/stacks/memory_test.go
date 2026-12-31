package stacks

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const mb, gb = 1 << 20, 1 << 30

func TestMemoryMountsAreRead(t *testing.T) {
	type want struct {
		size     int64
		mode     string
		noSize   bool
		editable bool
	}
	long := func(options string) string {
		return "services:\n  a:\n    volumes:\n      - {type: tmpfs, target: /run, " + options + "}\n"
	}
	key := func(entry string) string { return "services:\n  a:\n    tmpfs:\n      - " + entry + "\n" }
	for compose, w := range map[string]want{
		long("tmpfs: {size: 64m}"):                      {64 * mb, "", false, true},
		long("tmpfs: {size: 64MB}"):                     {64 * mb, "", false, true},
		long("tmpfs: {size: 64 mib}"):                   {64 * mb, "", false, true},
		long("tmpfs: {size: 65536k}"):                   {64 * mb, "", false, true},
		long("tmpfs: {size: 67108864}"):                 {64 * mb, "", false, true},
		long("tmpfs: {size: '67108864'}"):               {64 * mb, "", false, true},
		long("tmpfs: {size: 1.5g}"):                     {1536 * mb, "", false, true},
		long("tmpfs: {size: 1g, mode: 0700}"):           {gb, "0700", false, true},
		long("tmpfs: {size: 1g, mode: 01777}"):          {gb, "1777", false, true},
		long("tmpfs: {size: 1g, mode: 0o700}"):          {gb, "0700", false, true},
		long("tmpfs: {size: 1g, mode: '700'}"):          {gb, "0700", false, true},
		long("tmpfs: {size: 1g, mode: '0700'}"):         {gb, "0700", false, true},
		long("tmpfs: {size: 1g, mode: 448}"):            {gb, "0700", false, true},
		long("tmpfs: {size: 1g, mode: 700}"):            {gb, "1274", false, true}, // as Compose does: not octal
		long("tmpfs: {size: 1g, mode: 0}"):              {gb, "", false, true},     // for Docker, not given
		long("tmpfs: {size: 1g}, read_only: false"):     {gb, "", false, true},
		long("tmpfs: {size: 0}"):                        {0, "", true, true},
		long("tmpfs: {mode: 0700}"):                     {0, "0700", true, true},
		long("tmpfs: {}"):                               {0, "", true, true},
		long("read_only: false"):                        {0, "", true, true},
		long("tmpfs: {size: 100k}"):                     {100 << 10, "", false, false}, // not whole MB
		long("tmpfs: {size: '${SIZE}'}"):                {0, "", false, false},
		long("tmpfs: {size: 1e9}"):                      {0, "", false, false},
		long("tmpfs: {size: 64m, mode: '0o700'}"):       {64 * mb, "", false, false},
		long("tmpfs: {size: 64m, mode: '${MODE}'}"):     {64 * mb, "", false, false},
		long("tmpfs: {size: 64m, mode: 0900}"):          {64 * mb, "", false, false},
		long("tmpfs: {size: 64m, mode: 010000}"):        {64 * mb, "", false, false},
		long("tmpfs: {size: 64m, x-note: hi}"):          {64 * mb, "", false, false},
		long("tmpfs: {size: 64m}, read_only: true"):     {64 * mb, "", false, false},
		long("tmpfs: {size: 64m}, source: x"):           {64 * mb, "", false, false},
		long("tmpfs: {size: 64m}, bind: {}"):            {64 * mb, "", false, false},
		key("/run"):                                     {0, "", true, true},
		key("/run:size=64m"):                            {64 * mb, "", false, true},
		key("/run:size=64M"):                            {64 * mb, "", false, true},
		key("/run:size=67108864"):                       {64 * mb, "", false, true},
		key("/run:mode=1777,size=2g"):                   {2 * gb, "1777", false, true},
		key("/run:mode=700"):                            {0, "0700", true, true},
		key("/run:size=0"):                              {0, "", true, false}, // no limit at all
		key("/run:mode=0"):                              {0, "", true, false},
		key("/run:mode=0o700,size=64m"):                 {64 * mb, "", false, false},
		key("/run:size=50%"):                            {0, "", false, false},
		key("/run:size=064m"):                           {0, "", false, false}, // octal, for Linux
		key("/run:size=64mb"):                           {0, "", false, false},
		key("/run:size=99999999999999999999"):           {0, "", false, false},
		key("/run:size=9223372036854775807g"):           {0, "", false, false},
		key("/run:size=100k"):                           {100 << 10, "", false, false},
		key("/run:size=${SIZE}"):                        {0, "", false, false},
		key("/run:${OPTIONS}"):                          {0, "", false, false},
		key("/run:size=64m,size=32m"):                   {32 * mb, "", false, false},
		key("/run:size=64m,noexec"):                     {64 * mb, "", false, false},
		key("/run:uid=1000"):                            {0, "", true, false},
		key("/run:size=64m,"):                           {64 * mb, "", false, false},
		key("run:size=64m"):                             {64 * mb, "", false, false},
		"services:\n  a:\n    tmpfs: /run:size=64m\n":   {64 * mb, "", false, true},
		"services:\n  a:\n    tmpfs: \"/run:size=1g\"":  {gb, "", false, true},
		"services:\n  a:\n    tmpfs: /run:size=64m,ro ": {64 * mb, "", false, false},
	} {
		got := mountsOf(t, compose)[0]
		if got.Type != "tmpfs" || (want{got.Size, got.Mode, got.NoSize, got.Editable}) != w || (got.Text == "") != w.editable {
			t.Errorf("%s\n got %+v\nwant %+v", compose, got, w)
		}
	}
	if m := mountsOf(t, key("/run/${USER:-me}:size=64m"))[0]; !m.Editable || m.Target != "/run/${USER:-me}" {
		t.Errorf("a variable in the path: %+v", m)
	}
}

func TestMemoryMountsAreWritten(t *testing.T) {
	const file = `services:
  app:
    image: x
    volumes:
      - data:/data # here
      # Scratch
      - type: tmpfs
        target: /tmp
        tmpfs:
          size: 65536k # enough
          mode: '700'
      - {type: tmpfs, target: /flow, tmpfs: {size: 1g}}
      - {type: tmpfs, target: /bare}
    tmpfs:
      - /run:mode=755,size=65536k # sockets
      - "/plain"
volumes:
  data: {}
`
	memory := func(size int64, mode string) Mount {
		return Mount{Type: "tmpfs", Target: "/new", Size: size, Mode: mode}
	}
	replace := func(old, next string) string {
		t.Helper()
		if !strings.Contains(file, old) {
			t.Fatalf("not in the file: %s", old)
		}
		return strings.Replace(file, old, next, 1)
	}
	const last = "      - {type: tmpfs, target: /bare}\n"
	for name, tc := range map[string]struct {
		change func([]Mount) []Mount
		want   string
	}{
		"nothing":                {func(ms []Mount) []Mount { return ms }, file},
		"the same mode, shorter": {at(4, func(m *Mount) { m.Mode = "755" }), file},
		"a new one":              {adding(memory(64*mb, "")), replace(last, last+"      - type: tmpfs\n        target: /new\n        tmpfs:\n          size: 64m\n")},
		"with a mode":            {adding(memory(2*gb, "1777")), replace(last, last+"      - type: tmpfs\n        target: /new\n        tmpfs:\n          size: 2g\n          mode: 01777\n")},
		"the size":               {at(1, func(m *Mount) { m.Size = 128 * mb }), replace("size: 65536k # enough", "size: 128m # enough")},
		"the mode":               {at(1, func(m *Mount) { m.Mode = "1777" }), replace("mode: '700'", "mode: '01777'")},
		"no more mode":           {at(1, func(m *Mount) { m.Mode = "" }), replace("          mode: '700'\n", "")},
		"the path":               {at(1, func(m *Mount) { m.Target = "/t" }), replace("target: /tmp", "target: /t")},
		"flow":                   {at(2, func(m *Mount) { m.Mode = "0700" }), replace("{size: 1g}", "{size: 1g, mode: 0700}")},
		"a size at last":         {at(3, func(m *Mount) { m.Size = 1536 * mb }), replace("target: /bare", "target: /bare, tmpfs: {size: 1536m}")},
		"key: the size":          {at(4, func(m *Mount) { m.Size = gb }), replace("mode=755,size=65536k", "mode=755,size=1g")},
		"key: the mode":          {at(4, func(m *Mount) { m.Mode = "700" }), replace("mode=755", "mode=0700")},
		"key: no more mode":      {at(4, func(m *Mount) { m.Mode = "" }), replace("mode=755,", "")},
		"key: the path":          {at(4, func(m *Mount) { m.Target = "/var/run" }), replace("/run:", "/var/run:")},
		"key: a size at last":    {at(5, func(m *Mount) { m.Size, m.Mode = 64*mb, "1777" }), replace(`"/plain"`, `"/plain:size=64m,mode=1777"`)},
		"key: to a volume": {at(5, func(m *Mount) { m.Type, m.Source = "volume", "data" }),
			strings.Replace(replace("      - \"/plain\"\n", ""), last, last+"      - \"data:/plain\"\n", 1)},
		"a volume to memory": {at(0, func(m *Mount) { m.Type, m.Source, m.Size = "tmpfs", "", 64*mb }),
			replace("- data:/data # here", "- type: tmpfs # here\n        target: /data\n        tmpfs:\n          size: 64m")},
		"memory to a volume": {at(2, func(m *Mount) { m.Type, m.Source, m.Size = "volume", "data", 0 }),
			replace("{type: tmpfs, target: /flow, tmpfs: {size: 1g}}", "{type: volume, target: /flow, source: data}")},
	} {
		got, err := editMountsOf(file, "app", tc.change)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s: got\n%s", name, got)
		}
		if p, vs, err := manager(t).Load(context.Background(), "s", []byte(got), nil); err != nil || len(vs) != 0 || p == nil {
			t.Errorf("%s: %v %+v", name, err, vs)
		}
	}
}

// What is written reads back as it was entered, for the editor and for Compose.
func TestMemoryMountsReadBack(t *testing.T) {
	for _, mode := range []string{"", "0700", "1777", "0755", "0007", "4755"} {
		for _, size := range []int64{mb, 64 * mb, 1023 * mb, gb, 1025 * mb, 8 * gb} {
			out, err := editMountsOf("services:\n  a:\n    image: x\n", "a", adding(Mount{Type: "tmpfs", Target: "/t", Size: size, Mode: mode}))
			if err != nil {
				t.Fatal(err)
			}
			if m := mountsOf(t, out)[0]; m.Size != size || m.Mode != mode || !m.Editable {
				t.Errorf("%d %q reads back %+v", size, mode, m)
			}
			p, _, err := manager(t).Load(context.Background(), "s", []byte(out), nil)
			if err != nil || p == nil {
				t.Fatalf("%v in\n%s", err, out)
			}
			got := p.Services["a"].Volumes[0].Tmpfs
			if int64(got.Size) != size || modeText(int64(got.Mode)) != mode {
				t.Errorf("%d %q is, for Compose, %+v", size, mode, got)
			}
		}
	}
}

func TestASingleTmpfsStaysOne(t *testing.T) {
	const file = "services:\n  a:\n    image: x\n    tmpfs: /run:size=64m # sockets\n"
	out, err := editMountsOf(file, "a", at(0, func(m *Mount) { m.Size = 128 * mb }))
	if err != nil || out != strings.Replace(file, "64m", "128m", 1) {
		t.Errorf("%v\n%s", err, out)
	}
	// One that another service has too.
	out, err = editMountsOf("x-t: &t /run:size=64m\nservices:\n  a:\n    image: x\n    tmpfs: *t\n  b:\n    image: x\n    tmpfs: *t\n", "a", at(0, func(m *Mount) { m.Size = 128 * mb }))
	if want := "x-t: &t /run:size=64m\nservices:\n  a:\n    image: x\n    tmpfs: /run:size=128m\n  b:\n    image: x\n    tmpfs: *t\n"; err != nil || out != want {
		t.Errorf("%v\n%s", err, out)
	}
	// The options of an entry, shared.
	out, err = editMountsOf("x-o: &o {size: 64m}\nservices:\n  a:\n    image: x\n    volumes:\n      - {type: tmpfs, target: /a, tmpfs: *o}\n  b:\n    image: x\n    volumes:\n      - {type: tmpfs, target: /b, tmpfs: *o}\n", "a", at(0, func(m *Mount) { m.Size = 128 * mb }))
	if err != nil || !strings.Contains(out, "x-o: &o {size: 64m}\n") || !strings.Contains(out, "target: /a, tmpfs: {size: 128m}") || !strings.Contains(out, "target: /b, tmpfs: *o") {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestMemoryMountsRefused(t *testing.T) {
	const file = "services:\n  app:\n    image: x\n    volumes: [data:/data]\n    tmpfs: [/run, '/x:size=64m,noexec']\nvolumes: {data: {}}\n"
	memory := func(change func(*Mount)) func([]Mount) []Mount {
		m := Mount{Type: "tmpfs", Target: "/m", Size: 64 * mb}
		change(&m)
		return adding(m)
	}
	for name, tc := range map[string]struct {
		change func([]Mount) []Mount
		field  string
	}{
		"no size":                      {memory(func(m *Mount) { m.Size = 0 }), "mounts.3.size"},
		"a size below zero":            {memory(func(m *Mount) { m.Size = -mb }), "mounts.3.size"},
		"less than a MB":               {memory(func(m *Mount) { m.Size = mb - 1 }), "mounts.3.size"},
		"not whole MB":                 {memory(func(m *Mount) { m.Size = 3 * mb / 2 }), "mounts.3.size"},
		"a mode that is not octal":     {memory(func(m *Mount) { m.Mode = "0800" }), "mounts.3.mode"},
		"a mode in letters":            {memory(func(m *Mount) { m.Mode = "rwx" }), "mounts.3.mode"},
		"a mode too short":             {memory(func(m *Mount) { m.Mode = "77" }), "mounts.3.mode"},
		"a mode too long":              {memory(func(m *Mount) { m.Mode = "17777" }), "mounts.3.mode"},
		"a mode for nobody":            {memory(func(m *Mount) { m.Mode = "0000" }), "mounts.3.mode"},
		"options in the mode":          {memory(func(m *Mount) { m.Mode = "700,exec" }), "mounts.3.mode"},
		"a source":                     {memory(func(m *Mount) { m.Source = "data" }), "mounts.3.source"},
		"read-only":                    {memory(func(m *Mount) { m.ReadOnly = true }), "mounts.3.read_only"},
		"a sub-folder":                 {memory(func(m *Mount) { m.SubFolder = "x" }), "mounts.3.sub_folder"},
		"later disks":                  {memory(func(m *Mount) { m.LaterDisks = true }), "mounts.3.later_disks"},
		"options in the path":          {memory(func(m *Mount) { m.Target = "/m:exec" }), "mounts.3.target"},
		"without a size, changed":      {at(1, func(m *Mount) { m.Target = "/run2" }), "mounts.1.size"},
		"with an option, changed":      {at(2, func(m *Mount) { m.Size = 32 * mb }), "mounts.2"},
		"a size for a volume":          {at(0, func(m *Mount) { m.Size = 64 * mb }), "mounts.0.size"},
		"a mode for a volume":          {at(0, func(m *Mount) { m.Mode = "0700" }), "mounts.0.mode"},
		"twice, once out of its key":   {func(ms []Mount) []Mount { m := ms[1]; m.Type = "volume"; return append(ms, m, m) }, "mounts.3"},
		"twice, moved both times over": {func(ms []Mount) []Mount { ms[1].Type = "volume"; return append(ms, ms[1]) }, "mounts.3"},
	} {
		_, err := editMountsOf(file, "app", tc.change)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != tc.field {
			t.Errorf("%s: %v (%+v)", name, err, fe)
		}
	}
	// The first size that is enough.
	if _, err := editMountsOf(file, "app", memory(func(m *Mount) { m.Size = mb })); err != nil {
		t.Error(err)
	}
}
