package stacks

import (
	"strings"

	"github.com/compose-spec/compose-go/v2/dotenv"
)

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
