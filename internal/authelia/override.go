package authelia

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/validate"
)

// MaxOverride bounds the text of an Authelia Override.
const MaxOverride = 64 << 10

// OverrideError reports a refused Authelia Override. Key is the path of the
// refused key, empty when the text as a whole is refused. The message may
// quote the Override: only the Owner and Proxy & SSO Administrators see it.
type OverrideError struct{ Key, Reason string }

func (e *OverrideError) Error() string {
	if e.Key == "" {
		return e.Reason
	}
	return e.Key + ": " + e.Reason
}

// RenderOverridden returns the generated configuration.yml with the Override
// merged in: maps merge, lists and scalars replace. A refused Override is an
// *OverrideError.
//
// The checks run on the decoded text, anchors, aliases and merge keys
// expanded, and Authelia is given that same data written out again: it never
// reads the text itself, so the two cannot understand it differently.
func RenderOverridden(in Input, text string) ([]byte, error) {
	if err := Validate(in); err != nil {
		return nil, err
	}
	patch, err := parseOverride(text)
	if err != nil {
		return nil, err
	}
	doc := configDoc(in)
	if err := checkOverride(nil, patch); err != nil {
		return nil, err
	}
	if err := merge(doc, patch, ""); err != nil {
		return nil, err
	}
	if disabled(doc, "totp") && disabled(doc, "webauthn") {
		return nil, &OverrideError{"webauthn.disable", "TOTP and WebAuthn cannot both be off: no second factor would be left"}
	}
	return marshalConfig(doc)
}

func parseOverride(text string) (m, error) {
	if len(text) > MaxOverride {
		return nil, &OverrideError{"", fmt.Sprintf("the Override is longer than %d KiB", MaxOverride>>10)}
	}
	empty := &OverrideError{"", "the Override is empty: delete it instead"}
	dec := yaml.NewDecoder(strings.NewReader(text))
	var root yaml.Node
	if err := dec.Decode(&root); errors.Is(err, io.EOF) {
		return nil, empty
	} else if err != nil {
		return nil, &OverrideError{"", err.Error()}
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return nil, &OverrideError{"", "the Override must be a single YAML document"}
	}
	var v any
	if err := root.Decode(&v); err != nil { // duplicate keys, too many aliases
		return nil, &OverrideError{"", err.Error()}
	}
	patch, ok := v.(m)
	switch {
	case v == nil || ok && len(patch) == 0:
		return nil, empty
	case !ok:
		return nil, &OverrideError{"", "the Override must be a YAML mapping (key: value) with text keys"}
	}
	return patch, nil
}

// overrideKeys are the top-level keys an Override may use: a name unknown
// here is refused, because Authelia still maps old names ("host",
// "jwt_secret") to refused settings.
var overrideKeys = []string{
	"default_2fa_method", "definitions", "duo_api", "identity_providers", "log",
	"ntp", "privacy_policy", "theme", "totp", "webauthn",
}

const (
	reasonForm    = "is set in the Authelia settings form"
	reasonOwn     = "is managed by Marineris"
	reasonFactors = "would weaken the second factor"
)

// refusedKeys are the other top-level keys of Authelia, with the reason.
var refusedKeys = map[string]string{
	"access_control":         "access rules come from the Routes page",
	"authentication_backend": "Users are managed by Marineris",
	"identity_validation":    reasonOwn,
	"server":                 reasonOwn,
	"storage":                reasonOwn,
	// The form has floors, and Marineris's own password pages follow it.
	"regulation":      "the Login ban " + reasonForm,
	"password_policy": reasonForm,
	// Beyond the form's durations: the cookies, their name and the store.
	"session": reasonForm + " or managed by Marineris",
	// Could send e-mail in clear, or the SMTP password elsewhere.
	"notifier": "e-mail is set in the Server e-mail form",
	// Certificates also trusted for the SMTP server.
	"certificates_directory": "would change which mail servers are trusted",
	// A listener without sign-in, open to the other containers.
	"telemetry": "would open an unprotected port to other containers",
}

var secretSuffixes = []string{"secret", "key", "password", "_file"}

// valueRules check the value given to one path.
var valueRules = map[string]func(v any) string{
	"totp.disable":     mustBeBool,
	"webauthn.disable": mustBeBool,
	// A code could be used twice.
	"totp.disable_reuse_security_policy": func(v any) string {
		if v != false {
			return reasonFactors + ": a code could be used twice"
		}
		return ""
	},
	// Authelia has no upper limit for these: each step of skew accepts two
	// more codes, and a long period keeps each one valid longer.
	"totp.skew":   intBetween(0, 2),
	"totp.period": intBetween(15, 60),
	"totp.allowed_periods": func(v any) string {
		list, ok := v.([]any)
		if !ok {
			return "must be a list"
		}
		for _, p := range list {
			if why := intBetween(15, 60)(p); why != "" {
				return why
			}
		}
		return ""
	},
	// Marineris generates "preferred".
	"webauthn.selection_criteria.user_verification": func(v any) string {
		if v != "preferred" && v != "required" {
			return reasonFactors + `: must be "preferred" or "required"`
		}
		return ""
	},
	// The old name of the key above.
	"webauthn.user_verification": func(any) string { return "use webauthn.selection_criteria.user_verification" },
	// debug writes the full address of every request (apps put tokens in
	// them), trace more; Administrators read the container's log.
	"log.level": func(v any) string {
		if v != "info" && v != "warn" && v != "error" {
			return `must be "info", "warn" or "error": the others write addresses that may hold tokens to the log`
		}
		return ""
	},
	// Could write into Authelia's own database file.
	"log.file_path": func(any) string { return "Authelia logs to its container's log" },
}

func mustBeBool(v any) string {
	if _, ok := v.(bool); !ok {
		return "must be true or false"
	}
	return ""
}

func intBetween(lo, hi int) func(any) string {
	return func(v any) string {
		if n, ok := v.(int); !ok || n < lo || n > hi {
			return fmt.Sprintf("must be a number between %d and %d", lo, hi)
		}
		return ""
	}
}

// checkOverride refuses what an Override may not set, at any depth.
func checkOverride(path []string, v any) error {
	switch v := v.(type) {
	case m:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			if err := checkKey(append(slices.Clone(path), k), k, v[k]); err != nil {
				return err
			}
		}
	case map[any]any: // yaml.v3 uses it when a key is not text
		return &OverrideError{strings.Join(path, "."), "has a key that is not text"}
	case []any:
		for i, item := range v {
			if err := checkOverride(append(slices.Clone(path), strconv.Itoa(i)), item); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkKey(path []string, k string, v any) error {
	full := strings.Join(path, ".")
	refuse := func(why string) error { return &OverrideError{full, why} }
	if err := validate.AutheliaKey(k); err != nil {
		return refuse(err.Error())
	}
	if len(path) == 1 && !slices.Contains(overrideKeys, k) {
		if why, ok := refusedKeys[k]; ok {
			// Name the setting itself: "session.name", not "session".
			if section, ok := v.(m); ok && len(section) > 0 {
				full += "." + slices.Min(slices.Collect(maps.Keys(section)))
			}
			return refuse(why)
		}
		return refuse("is not a key an Override may set")
	}
	for _, suffix := range secretSuffixes {
		if strings.HasSuffix(k, suffix) {
			return refuse("secrets cannot be set in an Override")
		}
	}
	if k == "policy" || k == "default_policy" || k == "authorization_policy" {
		s, ok := v.(string)
		if !ok || strings.EqualFold(s, "one_factor") || strings.EqualFold(s, "bypass") {
			return refuse("must ask for two factors")
		}
	}
	if rule := valueRules[full]; rule != nil {
		if why := rule(v); why != "" {
			return refuse(why)
		}
	}
	return checkOverride(path, v)
}

// merge merges patch into doc. Only a map may take the place of a generated
// map: "webauthn: ~" would otherwise drop everything Marineris sets there.
func merge(doc, patch m, path string) error {
	for k, v := range patch {
		cur, generated := doc[k].(m)
		next, isMap := v.(m)
		switch {
		case generated && !isMap:
			return &OverrideError{path + k, "must be a mapping (key: value)"}
		case generated:
			if err := merge(cur, next, path+k+"."); err != nil {
				return err
			}
		default:
			doc[k] = v
		}
	}
	return nil
}

func disabled(doc m, method string) bool {
	section, _ := doc[method].(m)
	return section["disable"] == true
}

func marshalConfig(doc m) ([]byte, error) {
	b, err := yaml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return bytes.Join([][]byte{[]byte(generatedHeader), b}, nil), nil
}
