package stacks

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Only the lines of what changed are written again, however the file is laid out.
func TestTheLayoutOfTheRestIsKept(t *testing.T) {
	image := func(doc *yaml.Node) {
		mapSet(mapGet(mapGet(doc.Content[0], "services"), "a"), "image", &yaml.Node{Kind: yaml.ScalarNode, Value: "new"})
	}
	for name, file := range map[string]string{
		"blank lines":      "\n\nservices:\n\n  a:\n\n    image: old\n\n    restart: always\n\n\n",
		"wide indentation": "services:\n      a:\n            image: old\n            ports:\n            -   1:1\n            -   2:2\n",
		"a header":         "---\n# top\nservices:\n  a:\n    image: old\n# end\n",
		"block texts":      "services:\n  a:\n    command: |\n      one\n\n      two   # no comment\n    entrypoint: >-\n      folded\n      text\n    image: old\n",
		"flow, on lines":   "services:\n  a:\n    command: [ a,\n               b ]\n    image: old\n    x-m: { a: 1,\n      b: 2 }\n",
		"quotes":           "services:\n  a:\n    'restart': \"no\"\n    image: old\n    x-t: \"caf\\u00e9\"\n",
		"no last line end": "services:\n  a:\n    image: old\n    restart: 'no'",
		"Windows":          "services:\r\n  a:\r\n    image: old\r\n    restart: always\r\n",
	} {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(file), &doc); err != nil {
			t.Fatal(err)
		}
		if out, err := render(&doc, []byte(file)); err != nil || string(out) != file {
			t.Errorf("%s, unchanged: %v\n%q", name, err, out)
		}
		image(&doc)
		out, err := render(&doc, []byte(file))
		if want := strings.Replace(file, "image: old", "image: new", 1); err != nil || string(out) != want {
			t.Errorf("%s: %v\n%q\n%q", name, err, out, want)
		}
	}
}

// What an edit does not name says the same afterwards, however it is written, and
// the file keeps its line ends.
func TestAnEditOfAMountChangesNothingElse(t *testing.T) {
	t.Parallel()
	const before, after = "services:\n  app:\n    image: a\n", "    volumes:\n      - ./b:/b\n      - films:/films\nvolumes: {films: }\n"
	for name, rest := range map[string]string{
		"empty values, flow":       "    environment: {A: , B: x}\n",
		"no values, flow":          "    environment: {A, B: x}\n",
		"empty values, block":      "    environment:\n      A:\n      B: ~\n      C: null\n      D: ''\n",
		"empty items":              "    x-a: [~, '', null, {b: }]\n    x-b:\n      -\n      - a\n",
		"an empty key":             "    x-a: {? : b}\n",
		"empty, with an anchor":    "    x-a: &a\n    x-b: {c: *a, d: &d , e: *d}\n",
		"quotes and escapes":       "    command: [\"a\", 'b', \"c\\n\\td\\x00\\u00e9\"]\n    x-a: 'it''s'   \n",
		"a literal text":           "    command: |\n      a\n\n        b\n      c\n",
		"folded texts":             "    command: >-\n      a\n      b\n\n      c   \n\n    x-a: |+\n      z\n\n\n    x-b: 1\n",
		"texts on several lines":   "    command: \"a\n      b\n\n      c\"\n    x-a: a\n      b\n",
		"numbers and dates":        "    ports:\n      - 80:80\n      - \"22:22\"\n      - 0o17\n      - 017\n      - 2001-01-01\n",
		"a long line":              "    x-a: " + strings.Repeat("word ", 80) + "\n",
		"tags and explicit keys":   "    ? x-k\n    : v\n    x-e: !!binary aGk=\n    x-t: !foo bar\n    x-n: !foo\n",
		"comments, one ends lines": "    #a\n\n    #b\n    x-u: 1 #c\n    #d\n    x-v: # e\n      - 1\n      # f\n\n      -   b: 2\n          c: 3\n",
	} {
		for _, end := range []string{"\n", "\r\n"} {
			for _, last := range []bool{true, false} {
				file := strings.ReplaceAll(before+rest+after, "\n", end)
				if !last {
					file = strings.TrimSuffix(file, end)
				}
				t.Run(fmt.Sprintf("%s, %q, last %v", name, end, last), func(t *testing.T) {
					services, err := Services([]byte(file))
					if err != nil {
						t.Fatal(err)
					}
					mounts := services[0].Mounts
					mounts[0].Target = "/new"
					got, _, err := EditService([]byte(file), nil, "app", ServiceEdit{Mounts: &mounts})
					if want := strings.Replace(file, "./b:/b", "./b:/new", 1); err != nil || string(got) != want {
						t.Errorf("%v\n%q\nwant\n%q", err, got, want)
					}
					// A volume added at the end of the file, on the line of the others.
					mounts = append(mounts, Mount{Type: MountVolume, Source: "more", Target: "/more"})
					if got, _, err = EditService([]byte(file), nil, "app", ServiceEdit{Mounts: &mounts}); err != nil {
						t.Fatal(err)
					}
					var a, b map[string]any
					if err := yaml.Unmarshal([]byte(file), &a); err != nil {
						t.Fatal(err)
					}
					if err := yaml.Unmarshal(got, &b); err != nil {
						t.Fatal(err)
					}
					if films, there := b["volumes"].(map[string]any)["films"]; !there || films != nil {
						t.Errorf("films is %#v", films)
					}
					for _, doc := range []map[string]any{a, b} {
						delete(doc, "volumes")
						delete(doc["services"].(map[string]any)["app"].(map[string]any), "volumes")
					}
					if !reflect.DeepEqual(a, b) {
						t.Errorf("%v\n%v", a, b)
					}
					if ends := strings.Count(string(got), end); ends != strings.Count(string(got), "\n") || strings.HasSuffix(string(got), end) != last {
						t.Errorf("line ends: %q", got)
					}
				})
			}
		}
	}
}

// Above some length, the library lays the file out: its line ends stay.
func TestALongFileKeepsItsLineEnds(t *testing.T) {
	t.Parallel()
	file := "services:\r\n  a:\r\n    image: old\r\n" + strings.Repeat("# more\r\n", maxLaidOut)
	image := "new"
	out, _, err := EditService([]byte(file), nil, "a", ServiceEdit{Image: &image})
	if err != nil || !strings.Contains(string(out), "image: new\r\n") || strings.Count(string(out), "\n") != strings.Count(string(out), "\r\n") {
		t.Errorf("%v\n%.80q", err, out)
	}
}

// An entry added after a last line without an end gives it that of the others.
func TestAnEntryAddedAtTheEndOfAWindowsFile(t *testing.T) {
	t.Parallel()
	const file = "services:\r\n  a:\r\n    volumes:\r\n      - ./a:/a"
	mounts := []Mount{{ID: "volumes/0", Type: MountBind, Source: "./a", Target: "/a"}, {Type: MountBind, Source: "./b", Target: "/b"}}
	if out, _, err := EditService([]byte(file), nil, "a", ServiceEdit{Mounts: &mounts}); err != nil || string(out) != file+"\r\n      - ./b:/b" {
		t.Errorf("%v\n%q", err, out)
	}
}
