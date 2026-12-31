package stacks

import (
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// An NFS share, from the fields of its form to the options of Docker's local
// driver and back. Docker gives the options to the kernel itself, without the
// mount program: "addr" is required, and version 3 needs "nolock", because no
// lock service runs beside Docker. Without it, the kernel answers "input/output
// error" (Docker 29.10.2 against NFS-Ganesha 6.5, 2026-12-31).

var nfsVersions = []string{"3", "4", "4.0", "4.1", "4.2"}

// nfsTaken are the options that "other options" may not hold.
var nfsTaken = func() map[string]string {
	taken := map[string]string{"addr": "it is the server", "ro": "use Read-only", "rw": "use Read-only"}
	for _, name := range []string{"nfsvers", "vers", "minorversion", "v2", "v3", "v4", "v4.0", "v4.1", "v4.2"} {
		taken[name] = "use Version"
	}
	for _, name := range []string{"suid", "nosuid", "dev", "nodev"} {
		taken[name] = "Marineris always adds nosuid and nodev"
	}
	return taken
}()

// readNFS reads the driver options of a share; false when the form cannot say all
// of them.
func readNFS(options map[string]string) (Share, bool) {
	var s Share
	_, folder, ok := strings.Cut(options["device"], ":/")
	s.Folder = "/" + folder
	seen := map[string]bool{}
	var others []string
	for option := range strings.SplitSeq(options["o"], ",") {
		name, value, hasValue := strings.Cut(option, "=")
		field := name
		switch name {
		case "addr":
			s.Server = value
		case "nfsvers", "vers":
			field, s.Version = "version", value
			ok = ok && value != ""
		case "ro", "rw":
			field, s.ReadOnly = "ro", name == "ro"
			ok = ok && !hasValue
		case "nosuid", "nodev", "nolock":
			ok = ok && !hasValue
		case "":
			ok = ok && !hasValue
			continue
		default:
			others = append(others, option)
			continue
		}
		ok = ok && !seen[field]
		seen[field] = true
	}
	if s.Version == "" && options["type"] == "nfs4" {
		s.Version = "4"
	}
	if seen["nolock"] && s.Version != "3" {
		others = append(others, "nolock") // Marineris only adds it for version 3
	}
	s.Options = strings.Join(others, ",")
	return s, ok && s.checkNFS(s) == nil
}

// checkNFS says what is wrong with a share that the editor writes; was is what
// the file has of it.
func (s Share) checkNFS(was Share) *FieldError {
	if err := checkServer(s.Server); err != nil {
		return err
	}
	bare := cutVariables(s.Folder)
	switch {
	case strings.Contains(s.Folder, ","):
		return refuseShare("folder", "the exported folder cannot contain a comma")
	case !strings.HasPrefix(s.Folder, "/") || unseen.MatchString(s.Folder) || strings.Contains(bare, "${"):
		return refuseShare("folder", "the exported folder %q must start with / (/volume1/films)", s.Folder)
	case !slices.Contains(nfsVersions, s.Version) && (s.Version != "" || was.Version != "" || was.Server == ""):
		return refuseShare("version", "unknown version of NFS %q (4 or 3)", s.Version)
	}
	return checkOptions(s.Options, nfsTaken)
}

// writeNFS writes in the driver options what differs from the share they had, none
// for a new one.
func (s Share) writeNFS(opts *yaml.Node, was Share) {
	var list optionList
	var kind, host string
	if o := mapGet(opts, "o"); o != nil {
		list = strings.Split(o.Value, ",")
	}
	if t := mapGet(opts, "type"); t != nil {
		kind = t.Value
	}
	if d := mapGet(opts, "device"); d != nil {
		host, _, _ = strings.Cut(d.Value, ":/")
	}
	if s.Server != was.Server {
		list = list.set("addr="+s.Server, "addr")
		host = "" // "addr" alone counts
	}
	// Docker looks up the name of the server for the type "nfs" only.
	if s.Version != was.Version || kind != "nfs" && s.Version != "" {
		name := "nfsvers"
		if i := list.index("vers"); i >= 0 {
			name = "vers"
		}
		option := ""
		if s.Version != "" {
			option = name + "=" + s.Version
		}
		list = list.set(option, name)
	}
	if s.Options != was.Options {
		for option := range strings.SplitSeq(was.Options, ",") {
			if i := slices.Index(list, option); i >= 0 {
				list = slices.Delete(list, i, i+1)
			}
		}
	}
	if s.ReadOnly != was.ReadOnly {
		option := ""
		if s.ReadOnly {
			option = "ro"
		}
		list = list.set(option, "ro", "rw")
	}
	list = list.set("nosuid", "nosuid").set("nodev", "nodev")
	if s.Options != was.Options && s.Options != "" {
		list = append(list, strings.Split(s.Options, ",")...)
	}
	if s.Version != was.Version {
		switch {
		case s.Version == "3" && list.index("nolock", "lock") < 0:
			list = append(list, "nolock")
		case was.Version == "3" && !slices.Contains(strings.Split(s.Options, ","), "nolock"):
			list = list.set("", "nolock")
		}
	}
	setText(opts, "type", "nfs")
	setText(opts, "o", list.String())
	setText(opts, "device", host+":"+s.Folder)
}
