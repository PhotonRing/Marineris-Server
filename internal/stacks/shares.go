package stacks

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/template"
)

// Network shares: which volumes are one, and what may be told of their options.
// The password of a share is shown by the file of its stack and by .env, and by
// nothing else: everything that quotes options or an error of Docker asks here.

// ShareKind is the kind of a Network share.
type ShareKind string

// The kinds of Network share.
const (
	NFS ShareKind = "NFS"
	SMB ShareKind = "SMB"
)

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

// passwordMask stands for a password. Docker writes the same in its errors.
const passwordMask = "********"

// passwordNames are the options that hold a password.
var passwordNames = []string{"password", "password2", "passwd", "pass"}

// mountFlags are the options Docker takes out of the list itself, wherever they
// are (github.com/moby/sys/mount), with those the policy looks for.
var mountFlags = words(`defaults ro rw suid nosuid dev nodev exec noexec sync async dirsync remount mand nomand
	atime noatime diratime nodiratime bind rbind unbindable runbindable private rprivate shared rshared slave rslave
	relatime norelatime strictatime nostrictatime move`)

// The options the SMB client of Linux knows (fs/smb/client/fs_context.c), without
// the "no" of those that can be turned off. It refuses to mount with any other.
var (
	smbSwitches = words(`user_xattr forceuid forcegid multichannel blocksend autotune lease hard soft perm delete
		mapposix mapchars dfs posixpaths linux posix unix case ignorecase brl handlecache forcemandatorylock forcemand
		setuidfromacl idsfromsid setuids dynperm intr strictsync serverino rwpidforward cifsacl acl locallease sign
		ignore_signature signloosely seal ac fsc mfsymlinks multiuser sloppy sharesock persistenthandles
		resilienthandles tcpnodelay sparse domainauto rdma modesid modefromsid rootfs compress witness nativesocket
		unicode nbsessinit guest _netdev auto lazytime`)
	smbValues = words(`user username domain dom workgroup ip addr unc source prefixpath servern netbiosname srcaddr
		iocharset uid gid cruid backupuid backupgid file_mode dir_mode dirmode port ver vers sec cache snapshot
		actimeo acregmax acdirmax closetimeo rsize wsize bsize esize rasize min_enc_offload retrans echo_interval
		handletimeout max_credits max_channels max_cached_dirs reparse symlink symlinkroot upcall_target cred
		credentials context fscontext defcontext rootcontext`)
)

func words(list string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(list) {
		out[w] = true
	}
	return out
}

func isSMBOption(option string) bool {
	name, _, hasValue := strings.Cut(strings.ToLower(strings.TrimSpace(option)), "=")
	return smbSwitches[name] || smbSwitches[strings.TrimPrefix(name, "no")] || hasValue && smbValues[name]
}

func isPasswordName(name string) bool {
	return slices.Contains(passwordNames, strings.ToLower(strings.TrimSpace(name)))
}

// MaskOptions returns the driver options of a volume as they may be shown: only
// what is read as a password is masked, so that any other change still shows.
// Masking twice changes nothing.
func MaskOptions(options map[string]string) map[string]string {
	out := maps.Clone(options)
	for key, value := range options {
		out[key], _ = maskOption(options, key, value)
	}
	return out
}

func maskOption(options map[string]string, key, value string) (string, []password) {
	switch {
	case isPasswordName(key):
		return passwordMask, []password{{whole: value}}
	case strings.EqualFold(strings.TrimSpace(key), "o"):
		kind := strings.ToLower(strings.TrimSpace(options["type"]))
		return maskList(value, kind == "cifs" || kind == "smb3")
	}
	return value, nil
}

// password is one found among options.
type password struct {
	// whole is what Docker gives the system: without the flags it takes out.
	whole string
	// written is the same with these flags.
	written string
	// tail is what follows its first comma: Docker's own mask stops there.
	tail string
}

// maskList masks the passwords of an "o" option, a list separated by commas.
//
// For SMB, a password goes on after a doubled comma, as Linux reads it. After a
// single one, what is no option of SMB is taken for the rest of a password with
// a comma: Linux refuses to mount with it, so that nothing that works is hidden.
// The flags Docker takes out of the list have their effect even there: they are
// always shown.
//
// Elsewhere a password ends at the comma, and one that a backslash precedes
// starts no option: it is part of a path of the overlay file system.
func maskList(list string, smb bool) (string, []password) {
	options := strings.Split(list, ",")
	var out []string
	var found []password
	for i := 0; i < len(options); {
		name, value, hasValue := strings.Cut(options[i], "=")
		escaped := !smb && i > 0 && strings.HasSuffix(options[i-1], `\`)
		if !hasValue || !isPasswordName(name) || escaped {
			out = append(out, options[i])
			i++
			continue
		}
		start, parts := i, []string{value}
		out = append(out, name+"="+passwordMask)
		i++
		if smb {
			var flags []string
			parts, flags, i = restOfPassword(options, i, parts)
			out = append(out, flags...)
		}
		_, written, _ := strings.Cut(strings.Join(options[start:i], ","), "=")
		found = append(found, password{whole: strings.Join(parts, ","), written: written, tail: strings.Join(parts[1:], ",")})
	}
	return strings.Join(out, ","), found
}

// restOfPassword reads the parts of an SMB password that follow a comma, from
// options[i]. It returns the flags met on the way, and where the password ends.
func restOfPassword(options []string, i int, parts []string) (all, flags []string, end int) {
	isFlag := func(o string) bool { return mountFlags[strings.TrimSpace(o)] }
	for i < len(options) {
		option := options[i]
		switch {
		case isFlag(option):
			flags = append(flags, option)
			i++
		case option == "":
			next := i + 1
			for next < len(options) && isFlag(options[next]) {
				next++
			}
			if next == len(options) {
				return parts, flags, i // a comma at the end
			}
			flags = append(flags, options[i+1:next]...)
			parts = append(parts, "", options[next])
			i = next + 1
		default:
			name, _, hasValue := strings.Cut(option, "=")
			if isSMBOption(option) || hasValue && isPasswordName(name) {
				return parts, flags, i
			}
			parts = append(parts, option)
			i++
		}
	}
	return parts, flags, i
}

// anyPassword finds the password options of a text, up to a comma or a space.
var anyPassword = regexp.MustCompile(`(?i)\b(` + strings.Join(passwordNames, "|") + `)=[^,\s]*[^,\s:"'` + "`" + `]`)

// shortPassword is the length under which a password is only looked for after
// the name of its option: masked everywhere, it would garble the text.
const shortPassword = 4

// MaskText masks passwords in a text about volumes with these options, such as
// an error of Docker, which quotes them.
func MaskText(text string, volumes ...map[string]string) string {
	var found []password
	for _, options := range volumes {
		for key, value := range options {
			_, some := maskOption(options, key, value)
			found = append(found, some...)
		}
	}
	names := `(?i)\b(` + strings.Join(passwordNames, "|") + `)(\s*=\s*)`
	var anywhere []string
	for _, p := range found {
		for _, value := range spellings(p.whole, p.written) {
			text = regexp.MustCompile(names+regexp.QuoteMeta(value)).ReplaceAllString(text, "${1}${2}"+passwordMask)
			anywhere = append(anywhere, value)
		}
		for _, tail := range spellings(p.tail) {
			text = regexp.MustCompile(regexp.QuoteMeta(passwordMask+","+tail)+"($|[,:\\s\"'`])").ReplaceAllString(text, passwordMask+"${1}")
		}
		for part := range strings.SplitSeq(p.whole, ",") {
			anywhere = append(anywhere, spellings(part)...)
		}
	}
	slices.SortFunc(anywhere, func(a, b string) int { return len(b) - len(a) }) // one can be in another
	for _, value := range anywhere {
		if len(value) >= shortPassword && value != passwordMask {
			text = strings.ReplaceAll(text, value, passwordMask)
		}
	}
	text = anyPassword.ReplaceAllString(text, "${1}="+passwordMask)
	return afterMask.ReplaceAllStringFunc(text, maskRest)
}

// afterMask finds a password already masked with the rest of its line, when it may
// go on there: Docker's mask stops at a comma, and anyPassword at a space.
var afterMask = regexp.MustCompile(`(?i)\b(?:` + strings.Join(passwordNames, "|") + `)=` + regexp.QuoteMeta(passwordMask) + `[,: \t][^\n]*`)

// maskRest masks what follows a masked password on its line, up to an option of SMB.
// Without one, it goes on to the last ": ", which the reason of an error follows.
func maskRest(line string) string {
	at := strings.Index(line, passwordMask) + len(passwordMask)
	masked, options := line[:at], strings.Split(line[at:], ",")
	// The first one is empty, or the end of the part that was masked.
	_, flags, end := restOfPassword(options, 1, nil)
	reason := ""
	if end == len(options) {
		last := &options[end-1]
		if i := strings.LastIndex(*last, ": "); i >= 0 {
			*last, reason = (*last)[:i], (*last)[i:]
		}
		_, flags, end = restOfPassword(options, 1, nil) // the last one can be an option without a value
	}
	rest := afterMask.ReplaceAllStringFunc(strings.Join(options[end:], ","), maskRest)
	if rest != "" {
		flags = append(flags, rest)
	}
	return strings.Join(append([]string{masked}, flags...), ",") + reason
}

// spellings returns values as they are and as Go quotes them, without the empty
// ones.
func spellings(values ...string) []string {
	var out []string
	for _, v := range values {
		if v == "" {
			continue
		}
		quoted := strconv.Quote(v)
		out = append(out, v)
		if quoted = quoted[1 : len(quoted)-1]; quoted != v {
			out = append(out, quoted)
		}
	}
	return out
}

// maskedError says the same as an error, without the passwords.
type maskedError struct {
	text string
	err  error
}

func (e *maskedError) Error() string { return e.text }
func (e *maskedError) Unwrap() error { return e.err }

// MaskError is MaskText for an error, which stays what it was for errors.Is and
// errors.As.
func MaskError(err error, volumes ...map[string]string) error {
	if err == nil {
		return nil
	}
	text := err.Error()
	if masked := MaskText(text, volumes...); masked != text {
		return &maskedError{masked, err}
	}
	return err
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

// maskedValue is the masked form of what a finding said of the options of a
// volume (canonical).
func maskedValue(value string) string {
	options, ok := readCanonical(value)
	if !ok {
		return value
	}
	return canonicalOptions(MaskOptions(options))
}

// readCanonical reads what canonical wrote of a map of strings.
func readCanonical(value string) (map[string]string, bool) {
	rest, ok := strings.CutPrefix(value, "{")
	if !ok {
		return nil, false
	}
	// The next string, quoted or not, up to one of the ends.
	next := func(ends ...string) (s, end string, ok bool) {
		if quoted, err := strconv.QuotedPrefix(rest); err == nil {
			s, _ = strconv.Unquote(quoted)
			rest = rest[len(quoted):]
		} else {
			at := len(rest)
			for _, e := range ends {
				if i := strings.Index(rest, e); i >= 0 {
					at = min(at, i)
				}
			}
			s, rest = rest[:at], rest[at:]
		}
		for _, e := range ends {
			if after, found := strings.CutPrefix(rest, e); found {
				rest = after
				return s, e, true
			}
		}
		return "", "", false
	}
	out := map[string]string{}
	for {
		key, _, ok := next(": ")
		if !ok {
			return nil, false
		}
		v, end, ok := next(", ", "}")
		if !ok {
			return nil, false
		}
		out[key] = v
		if end == "}" {
			return out, rest == ""
		}
	}
}
