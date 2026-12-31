package stacks

import (
	"fmt"

	"github.com/compose-spec/compose-go/v2/template"
)

// Network shares: which volumes are one, and with which options. What may be told of
// these is in share_masking.go.

// ShareKind is the kind of a Network share.
type ShareKind string

// The kinds of Network share.
const (
	NFS ShareKind = "NFS"
	SMB ShareKind = "SMB"
)

// localOptions are the options of Docker's own driver.
var localOptions = []string{"type", "o", "device"}

// ShareOf tells whether a volume with these driver options is a Network share,
// and of which kind: "" when it is not.
func ShareOf(options map[string]string) ShareKind {
	if isBound(options) {
		return "" // a folder of the host: Docker ignores the type
	}
	switch options["type"] {
	case "nfs", "nfs4":
		return NFS
	case "cifs":
		return SMB
	}
	return ""
}

// DeclaredOptions returns the driver options of the volumes a compose file
// declares, as written and with the variables of .env, even when the file cannot
// be loaded. It is for masking, not for judging.
func DeclaredOptions(composeYAML, env []byte) []map[string]string {
	docs, err := documents(composeYAML)
	if err != nil {
		return nil
	}
	variables, _ := parseEnv(env) // without them, the options as written
	var out []map[string]string
	for _, doc := range docs {
		volumes, _ := doc["volumes"].(map[string]any)
		for _, v := range volumes {
			volume, _ := v.(map[string]any)
			options, _ := volume["driver_opts"].(map[string]any)
			if len(options) == 0 {
				continue
			}
			written, resolved := map[string]string{}, map[string]string{}
			for key, value := range options {
				written[key] = fmt.Sprint(value)
				resolved[key] = written[key]
				if s, err := template.SubstituteWithOptions(written[key], func(name string) (string, bool) {
					v, ok := variables[name]
					return v, ok
				}, template.WithoutLogging); err == nil {
					resolved[key] = s
				}
			}
			out = append(out, written, resolved)
		}
	}
	return out
}
