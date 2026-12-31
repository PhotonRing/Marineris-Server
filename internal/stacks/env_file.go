package stacks

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/dotenv"
)

// EnvFileReaders returns, sorted by name, the services that receive every variable
// of .env, the passwords of shares among them: by "env_file" or "label_file", their
// own, that of a pre_start hook, or that of a service they extend.
func EnvFileReaders(composeYAML []byte) []string {
	docs, _ := documents(composeYAML) // a file that cannot be read has none
	out := []string{}
	for _, doc := range docs {
		out = append(out, envFileReaders(doc)...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func envFileReaders(doc map[string]any) []string {
	services, _ := doc["services"].(map[string]any)
	// Its path is relative to the folder of the stack, without a variable (PreScan).
	reads := func(spec map[string]any) bool {
		return slices.ContainsFunc([]string{"env_file", "label_file"}, func(key string) bool {
			return slices.ContainsFunc(filePaths(spec[key]), func(p string) bool { return path.Clean(p) == ".env" })
		})
	}
	var out []string
	for _, name := range slices.Sorted(maps.Keys(services)) {
		for of, seen := name, map[string]bool{}; !seen[of]; {
			seen[of] = true
			service, _ := services[of].(map[string]any)
			hooks, _ := service["pre_start"].([]any)
			if reads(service) || slices.ContainsFunc(hooks, func(h any) bool { hook, _ := h.(map[string]any); return reads(hook) }) {
				out = append(out, name)
				break
			}
			switch extends := service["extends"].(type) {
			case string:
				of = extends
			case map[string]any:
				of = fmt.Sprint(extends["service"])
			}
		}
	}
	return out
}

// setVariable gives a variable of .env another value, on the line that counts, or
// adds it at the end. The other lines stay as they are.
func setVariable(env []byte, name, value string) []byte {
	line := name + "=" + quoteVariable(value)
	lines := strings.Split(string(env), "\n")
	for i := len(lines) - 1; i >= 0; i-- { // the last one counts
		text := strings.TrimSpace(lines[i])
		key, _, ok := strings.Cut(text, "=")
		if !ok || strings.HasPrefix(text, "#") || strings.TrimSpace(strings.TrimPrefix(key, "export ")) != name {
			continue
		}
		if strings.HasPrefix(key, "export ") {
			line = "export " + line
		}
		if strings.HasSuffix(lines[i], "\r") {
			line += "\r"
		}
		lines[i] = line
		return []byte(strings.Join(lines, "\n"))
	}
	if last := len(lines) - 1; lines[last] == "" {
		lines[last] = line
	} else {
		lines = append(lines, line)
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

// quoteVariable quotes a value of .env: parseEnv trims what is not, and takes
// everything between the first and the last quote as it is. Compose reads the file
// in its own way when a service has it as "env_file": the quotes are those that
// give it the same value, when there are.
func quoteVariable(value string) string {
	for _, quote := range []string{`"`, `'`} {
		read, err := dotenv.UnmarshalWithLookup("V="+quote+value+quote, nil)
		if err == nil && read["V"] == value {
			return quote + value + quote
		}
	}
	return `"` + value + `"`
}
