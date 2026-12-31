package stacks

import (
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
