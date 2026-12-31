package stacks

import (
	"fmt"
	"math"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// An SMB share, from the fields of its form to the options of Docker's local
// driver and back. Recorded on Docker 29.10.2 against Samba 4.22 (2026-12-31):
//
//   - Docker looks up the name of the server in "device" by itself. An IPv6
//     address has to be between brackets there, and in "addr" too.
//   - A password goes on after a doubled comma, and ends at a single one. Every
//     other character reaches the server as it is.
//   - Docker takes its own flags ("ro") out of the list, even from a password.

// smbTaken are the options that "other options" may not hold.
var smbTaken = func() map[string]string {
	taken := map[string]string{
		"username": "it is the user", "user": "it is the user", "uid": "it has its own field", "gid": "it has its own field",
		"ro": "use Read-only", "rw": "use Read-only", "sep": "options are separated by commas",
	}
	for _, name := range []string{"addr", "ip", "unc", "source"} {
		taken[name] = "it is the server"
	}
	for _, name := range []string{"suid", "nosuid", "dev", "nodev"} {
		taken[name] = "Marineris always adds nosuid and nodev"
	}
	return taken
}()

// passwordVariable is a password that is only the variable of .env it is in.
var passwordVariable = regexp.MustCompile(`^\$(?:\{([a-zA-Z_][a-zA-Z0-9_]*)(?::?\?[^{}]*)?\}|([a-zA-Z_][a-zA-Z0-9_]*))$`)

// variableOf returns the name of the variable a password is, "" when it is
// written in the file.
func variableOf(password string) string {
	m := passwordVariable.FindStringSubmatch(password)
	if m == nil {
		return ""
	}
	return m[1] + m[2]
}

// smbOptions splits the list of an SMB share, each password in one piece; false
// when one does not end where it seems to: with a flag of Docker inside, or a single
// comma. The flags that follow one are options as any other. Empty options are left out: after a
// password, one would join it to an option added later.
func smbOptions(list string) (optionList, bool) {
	options := strings.Split(list, ",")
	var out optionList
	for i := 0; i < len(options); {
		if options[i] == "" {
			i++
			continue
		}
		name, value, hasValue := strings.Cut(options[i], "=")
		if !hasValue || !isPasswordName(name) {
			out = append(out, options[i])
			i++
			continue
		}
		parts, flags, end := restOfPassword(options, i+1, []string{value})
		written := strings.Join(parts, ",")
		whole := strings.Join(options[i:i+len(parts)], ",")
		if whole != name+"="+written || strings.Contains(strings.ReplaceAll(written, ",,", ""), ",") {
			return nil, false
		}
		out = append(append(out, whole), flags...)
		i = end
	}
	return out, true
}

// readSMB reads the driver options of a share, and its password as the file has
// it; false when the form cannot say all of them.
func readSMB(options map[string]string) (s Share, password string, ok bool) {
	list, ok := smbOptions(options["o"])
	host, folder, found := strings.Cut(strings.TrimPrefix(options["device"], "//"), "/")
	ok = ok && found && strings.HasPrefix(options["device"], "//")
	s.Server, s.Folder = host, folder
	if ip, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil && ip.Is6() {
		ok = ok && strings.HasPrefix(host, "[") && list.index("addr", "ip") >= 0
		s.Server = strings.Trim(host, "[]")
	}
	seen := map[string]bool{}
	var others []string
	for _, option := range list {
		name, value, hasValue := strings.Cut(option, "=")
		field := name
		switch name {
		case "addr", "ip":
			field = "addr"
			ok = ok && value == s.Server
		case "username", "user":
			field, s.User = "user", value
			ok = ok && value != ""
		case "password", "pass":
			field, password = "password", value
			ok = ok && hasValue
		case "uid":
			s.UID = value
			ok = ok && value != ""
		case "gid":
			s.GID = value
			ok = ok && value != ""
		case "ro", "rw":
			field, s.ReadOnly = "ro", name == "ro"
			ok = ok && !hasValue
		case "nosuid", "nodev":
			ok = ok && !hasValue
		default:
			others = append(others, option)
			continue
		}
		ok = ok && !seen[field]
		seen[field] = true
	}
	s.Options = strings.Join(others, ",")
	return s, password, ok && s.checkSMB(s) == nil
}

// checkSMB says what is wrong with a share that the editor writes; was is what
// the file has of it.
func (s Share) checkSMB(was Share) *FieldError {
	if err := checkServer(s.Server); err != nil {
		return err
	}
	if msg := checkSMBText(s.Folder); msg != "" {
		return refuseShare("folder", "the share %s", msg)
	}
	switch {
	case s.Folder == "" || strings.HasPrefix(s.Folder, "/") || strings.Contains(s.Folder, `\`):
		return refuseShare("folder", `the name of the share is required, without the server, and with "/" before a folder of it (films, films/series)`)
	case strings.ContainsAny(cutVariables(s.Folder), "%?"):
		return refuseShare("folder", "the share cannot contain %% or ?: Docker reads it as an address")
	}
	isNew := was.Server == ""
	guest := slices.Contains(strings.Split(s.Options, ","), "guest")
	if msg := checkSMBText(s.User); msg != "" {
		return refuseShare("user", "the user %s", msg)
	}
	if s.User == "" && !guest && (isNew || was.User != "") {
		return refuseShare("user", "the user is required")
	}
	if err := checkPassword(s.Password); err != nil {
		return err
	}
	if s.Password == "" && !guest && isNew {
		return refuseShare("password", "the password is required")
	}
	for _, id := range []struct{ field, name, value, was string }{{"uid", "UID", s.UID, was.UID}, {"gid", "GID", s.GID, was.GID}} {
		if id.value == "" && (isNew || id.was != "") {
			return refuseShare(id.field, "the %s of the files is required: the one the app runs with, often given by its variable P%s", id.name, id.name)
		}
		if id.value != "" && !isID(id.value) {
			return refuseShare(id.field, "the %s is a number, not %q", id.name, id.value)
		}
	}
	return checkOptions(s.Options, smbTaken)
}

// isID reports whether a value is a UID or a GID, or a variable for one.
func isID(value string) bool {
	if variable.MatchString(value) && cutVariables(value) == "" {
		return !strings.Contains(value, ",")
	}
	n, err := strconv.ParseUint(value, 10, 32)
	return err == nil && n != math.MaxUint32 // which means "none"
}

// checkSMBText says what is wrong with the name of a share or a user.
func checkSMBText(value string) string {
	bare := cutVariables(value)
	switch {
	case strings.Contains(value, ","):
		return "cannot contain a comma"
	case unseen.MatchString(value):
		return "cannot contain a new line"
	case strings.Contains(strings.ReplaceAll(bare, "$$", ""), "$"):
		return "cannot contain a single $: write $$ for one"
	}
	return ""
}

// checkPassword says what is wrong with a new password, without quoting it.
func checkPassword(password string) *FieldError {
	if unseen.MatchString(password) {
		return refuseShare("password", "the password cannot contain a new line, nor another invisible character than a space")
	}
	for i, part := range strings.Split(password, ",") {
		if i > 0 && (mountFlags[strings.TrimSpace(part)] || strings.HasPrefix(part, "addr=")) {
			return refuseShare("password", "Docker takes a word that follows a comma of this password for an option, and the server would get another password: choose one without a comma")
		}
	}
	return nil
}

// smbPassword is a password as the list of options has it.
func smbPassword(password string) string { return strings.ReplaceAll(password, ",", ",,") }

// writeSMB writes in the driver options what differs from the share they had, none
// for a new one. password is what the file says of it, "" to leave it.
func (s Share) writeSMB(opts *yaml.Node, was Share, password string) {
	var list optionList
	if o := mapGet(opts, "o"); o != nil {
		list, _ = smbOptions(o.Value) // read before
	}
	// set changes the option where it is, under the name it has.
	set := func(value string, names ...string) {
		name := names[0]
		if i := list.index(names...); i >= 0 {
			name, _, _ = strings.Cut(list[i], "=")
		}
		list = list.set(name+"="+value, name)
	}
	ip, err := netip.ParseAddr(s.Server)
	isIPv6 := err == nil && ip.Is6()
	if s.Server != was.Server && (isIPv6 || list.index("addr", "ip") >= 0) {
		set(s.Server, "addr", "ip")
	}
	if s.User != was.User {
		if s.User == "" {
			list = list.set("", "username", "user")
		} else {
			set(s.User, "username", "user")
		}
	}
	if password != "" {
		set(password, "password", "pass")
	}
	if s.UID != was.UID {
		set(s.UID, "uid")
	}
	if s.GID != was.GID {
		set(s.GID, "gid")
	}
	list = list.setCommon(s, was)
	setText(opts, "type", "cifs")
	setText(opts, "o", list.String())
	if s.Server != was.Server || s.Folder != was.Folder {
		host := s.Server
		if isIPv6 {
			host = "[" + host + "]"
		}
		setText(opts, "device", "//"+host+"/"+s.Folder)
	}
}

// --- The password in .env ----------------------------------------------------

// keepPassword puts a password in .env and returns what the file says of it, ""
// when that does not change: it is already the variable of this share alone. One
// that a service gets with the whole of .env is not: it may use it. written is what
// the file has now.
func keepPassword(doc *yaml.Node, env []byte, volume, password, written string) (inFile string, next []byte, err *FieldError) {
	variables, unread := parseEnv(env)
	if unread != nil {
		return "", nil, refuseShare("password", "the password goes to .env, which cannot be read: %v", unread)
	}
	value := smbPassword(password)
	var file map[string]any
	_ = doc.Decode(&file)
	if name := variableOf(written); name != "" && mentions(doc, name) == 1 && len(envFileReaders(file)) == 0 {
		return "", setVariable(env, name, value), nil
	}
	base := strings.ToUpper(notInVariable.ReplaceAllString(volume, "_")) + "_PASSWORD"
	if base[0] >= '0' && base[0] <= '9' {
		base = "SHARE_" + base
	}
	name := base
	for i := 2; ; i++ {
		if _, taken := variables[name]; !taken && mentions(doc, name) == 0 {
			break
		}
		name = fmt.Sprintf("%s_%d", base, i)
	}
	return "${" + name + "}", setVariable(env, name, value), nil
}

var notInVariable = regexp.MustCompile(`[^a-zA-Z0-9_]`)

// mentions counts the places of a document that name a variable, or something
// else the same way.
func mentions(n *yaml.Node, name string) int {
	word := regexp.MustCompile(`\b` + name + `\b`)
	var count func(n *yaml.Node) int
	count = func(n *yaml.Node) int {
		total := 0
		if n.Kind == yaml.ScalarNode {
			total = len(word.FindAllString(n.Value, -1))
		}
		for _, x := range n.Content {
			total += count(x)
		}
		return total
	}
	return count(n)
}
