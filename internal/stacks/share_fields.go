package stacks

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Share is a Network share declared in a compose file, as the form of the stack
// page has it. Only a new one needs a mount to be of use: its Name is the key of
// the volume.
//
// To add a field: read it and write it in the functions of its kind (nfs.go, smb.go), judge
// it there too. It must be comparable: a share was changed when a field was.
type Share struct {
	Name string    `json:"name"`
	Kind ShareKind `json:"kind"`
	// New asks for a share the file does not have yet. Otherwise the share of
	// this name is changed.
	New bool `json:"new,omitempty"`

	Server string `json:"server"`
	// Folder is the path that an NFS server exports, or the name of an SMB share.
	Folder string `json:"folder"`
	// Version of NFS. Empty when the file gives none: the system then takes 3.
	Version  string `json:"version"`
	ReadOnly bool   `json:"read_only"`

	// Of an SMB share: its account, and whose the files are in the containers.
	User string `json:"user"`
	UID  string `json:"uid"`
	GID  string `json:"gid"`
	// Password is only ever sent: a new one, or "" to leave the one there is.
	Password string `json:"password,omitempty"`
	// HasPassword: there is one. PasswordInFile: it is written in the compose file,
	// not in .env.
	HasPassword    bool `json:"has_password"`
	PasswordInFile bool `json:"password_in_file"`

	// Options are those without a field, separated by commas.
	Options string `json:"options"`

	// Editable: the fields above say all that the options do. The others are only
	// given with one that is.
	Editable bool `json:"editable"`
}

// ShareView is a share of the file and the services that mount it.
type ShareView struct {
	Share
	UsedBy []string `json:"used_by"`
}

// sameAs reports whether two shares say the same.
func (s Share) sameAs(o Share) bool { return s.said() == o.said() }

func (s Share) said() Share {
	s.New, s.Editable, s.HasPassword, s.PasswordInFile = false, false, false, false
	return s
}

func (s Share) trimmed() Share {
	for _, field := range []*string{&s.Name, &s.Server, &s.Folder, &s.User, &s.UID, &s.GID} { // not the password
		*field = strings.TrimSpace(*field)
	}
	var options []string
	for option := range strings.SplitSeq(s.Options, ",") {
		if option = strings.TrimSpace(option); option != "" {
			options = append(options, option)
		}
	}
	s.Options = strings.Join(options, ",")
	return s
}

// Shares reads the Network shares a compose document declares, in file order. Of
// their passwords, it only tells whether there is one, there or in .env.
func Shares(composeYAML, env []byte) ([]ShareView, error) {
	doc, services, err := parse(composeYAML)
	if err != nil {
		return nil, err
	}
	variables, _ := parseEnv(env) // without them, those in the file
	out := []ShareView{}
	for _, d := range readShares(doc) {
		s := d.Share
		if s.Editable && d.password != "" {
			name := variableOf(d.password)
			s.PasswordInFile = name == ""
			s.HasPassword = s.PasswordInFile || variables[name] != ""
		}
		view := ShareView{Share: s, UsedBy: []string{}}
		for i := 0; i+1 < len(services.Content); i += 2 {
			if slices.ContainsFunc(readMounts(services.Content[i+1]), func(m Mount) bool { return m.Type == MountVolume && m.Source == s.Name }) {
				view.UsedBy = append(view.UsedBy, services.Content[i].Value)
			}
		}
		out = append(out, view)
	}
	return out, nil
}

// declaredShare is a share and its password as the file has it, which may be a
// variable of .env.
type declaredShare struct {
	Share
	password string
}

func readShares(doc *yaml.Node) []declaredShare {
	var out []declaredShare
	top := mapGet(doc.Content[0], "volumes")
	declared := resolve(top)
	if declared == nil || declared.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(declared.Content); i += 2 {
		if s, ok := readShare(declared.Content[i].Value, declared.Content[i+1]); ok {
			if s.Editable && top != declared { // the list is written elsewhere
				s = declaredShare{Share: Share{Name: s.Name, Kind: s.Kind}}
			}
			out = append(out, s)
		}
	}
	return out
}

// readShare reads the declaration of a volume; false when it is no Network share.
func readShare(name string, decl *yaml.Node) (declaredShare, bool) {
	opts := resolve(valueOf(decl, "driver_opts"))
	if opts == nil || opts.Kind != yaml.MappingNode {
		return declaredShare{}, false
	}
	options := map[string]string{}
	for _, key := range localOptions {
		if v := resolve(valueOf(opts, key)); v != nil && v.Kind == yaml.ScalarNode {
			options[key] = v.Value
		}
	}
	kind := ShareOf(options)
	if kind == "" {
		return declaredShare{}, false
	}
	var read declaredShare
	understood := false
	switch {
	case !plainDeclaration(decl):
	case kind == NFS:
		read.Share, understood = readNFS(options)
	case kind == SMB:
		read.Share, read.password, understood = readSMB(options)
	}
	if !understood {
		read = declaredShare{}
	}
	read.Name, read.Kind, read.Editable = name, kind, understood
	return read, true
}

// plainDeclaration reports whether a volume says nothing that the form of a share
// would lose or change elsewhere.
func plainDeclaration(decl *yaml.Node) bool {
	var plain func(n *yaml.Node) bool
	plain = func(n *yaml.Node) bool {
		return n.Kind != yaml.AliasNode && n.Anchor == "" && !slices.ContainsFunc(n.Content, func(x *yaml.Node) bool { return !plain(x) })
	}
	if !plain(decl) {
		return false
	}
	for i := 0; i+1 < len(decl.Content); i += 2 {
		switch key := decl.Content[i].Value; {
		case key == "driver" && decl.Content[i+1].Value != "local":
			return false
		case !slices.Contains([]string{"driver", "driver_opts", "name", "labels"}, key) && !strings.HasPrefix(key, "x-"):
			return false
		}
	}
	opts := mapGet(decl, "driver_opts")
	for i := 0; i+1 < len(opts.Content); i += 2 {
		if !slices.Contains(localOptions, opts.Content[i].Value) || opts.Content[i+1].Kind != yaml.ScalarNode {
			return false
		}
	}
	return true
}

// sameShares reports whether none of the shares sent changes what the file has.
func sameShares(sent []Share, has []declaredShare) bool {
	return !slices.ContainsFunc(sent, func(s Share) bool {
		return s.New || !slices.ContainsFunc(has, func(h declaredShare) bool { return h.sameAs(s) })
	})
}

func refuseShare(field, msg string, args ...any) *FieldError {
	return &FieldError{Field: field, Message: "shares: " + fmt.Sprintf(msg, args...)}
}

// editShares creates and changes shares of the file, and returns .env with their
// passwords.
func editShares(doc *yaml.Node, env []byte, sent []Share) ([]byte, error) {
	seen := map[string]bool{}
	for i, s := range sent {
		s = s.trimmed()
		next, err := editShare(doc, env, s, seen[s.Name])
		if err != nil {
			err.Field = "shares." + strconv.Itoa(i) + "." + err.Field
			return nil, err
		}
		env = next
		seen[s.Name] = true
	}
	return env, nil
}

func editShare(doc *yaml.Node, env []byte, s Share, given bool) ([]byte, *FieldError) {
	if given {
		return nil, refuseShare("name", "the share %q is given twice", s.Name)
	}
	if s.Kind != NFS && s.Kind != SMB {
		return nil, refuseShare("kind", "unknown kind of share %q (NFS or SMB)", s.Kind)
	}
	if s.New {
		if !volumeNameRE.MatchString(s.Name) {
			return nil, refuseShare("name", "invalid volume name %q", s.Name)
		}
		top := volumesToChange(doc)
		if valueOf(top, s.Name) != nil {
			return nil, refuseShare("name", "the stack already has a volume named %q", s.Name)
		}
		opts := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		env, err := s.write(doc, env, opts, declaredShare{})
		if err != nil {
			return nil, err
		}
		text := func(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }
		top.Content = append(top.Content, text(s.Name), &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map",
			Content: []*yaml.Node{text("driver"), text("local"), text("driver_opts"), opts}})
		return env, nil
	}
	shares := readShares(doc)
	i := slices.IndexFunc(shares, func(x declaredShare) bool { return x.Name == s.Name })
	if i < 0 {
		return nil, refuseShare("name", "the file has no share %q", s.Name)
	}
	was := shares[i]
	switch {
	case s.sameAs(was.Share):
		return env, nil
	case !was.Editable:
		return nil, refuseShare("name", "the share %q can only be changed in compose.yaml", s.Name)
	case s.Kind != was.Kind:
		return nil, refuseShare("kind", "the share %q is of another kind (%s): create a new one", s.Name, was.Kind)
	}
	return s.write(doc, env, mapGet(mapGet(mapGet(doc.Content[0], "volumes"), s.Name), "driver_opts"), was)
}

// write checks a share, then writes what changed in its driver options, and its
// password in .env, which it returns.
func (s Share) write(doc *yaml.Node, env []byte, opts *yaml.Node, was declaredShare) ([]byte, *FieldError) {
	if s.Kind == NFS {
		if err := s.checkNFS(was.Share); err != nil {
			return nil, err
		}
		s.writeNFS(opts, was.Share)
		return env, nil
	}
	if err := s.checkSMB(was.Share); err != nil {
		return nil, err
	}
	password := ""
	if s.Password != "" {
		var err *FieldError
		if password, env, err = keepPassword(doc, env, s.Name, s.Password, was.password); err != nil {
			return nil, err
		}
		if password == "" && s.passwordOnly(was.Share) {
			return env, nil // the file stays as it is
		}
	}
	s.writeSMB(opts, was.Share, password)
	return env, nil
}

// passwordOnly reports whether a share says the same as another but for a new
// password.
func (s Share) passwordOnly(was Share) bool {
	s.Password = ""
	return s.sameAs(was)
}

// --- What the kinds have in common ---------------------------------------------

var (
	hostName   = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9._-]*[a-zA-Z0-9])?$`)
	optionName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.-]*$`)
	// partOfHost is what a name or an address may have around a variable.
	partOfHost = regexp.MustCompile(`^[a-zA-Z0-9._:-]*$`)
	unseen     = regexp.MustCompile(`[\x00-\x1f\x7f]`)
)

// alwaysAdded are the options that a share has whatever the form says, and their
// contraries, as the kinds refuse them (checkOptions).
var alwaysAdded = func() map[string]string {
	out := map[string]string{}
	for _, name := range []string{"suid", "nosuid", "dev", "nodev"} {
		out[name] = "Marineris always adds nosuid and nodev"
	}
	return out
}()

func isIPv6(server string) bool {
	ip, err := netip.ParseAddr(server)
	return err == nil && ip.Is6()
}

// checkServer says what is wrong with the name or address of a server.
func checkServer(server string) *FieldError {
	switch {
	case server == "":
		return refuseShare("server", "the name or address of the server is required")
	case strings.Contains(server, ","):
		return refuseShare("server", "the server cannot contain a comma")
	case strings.Contains(server, "/"): // even in a variable: the folder starts there
	case variable.MatchString(server) && partOfHost.MatchString(cutVariables(server)), hostName.MatchString(server):
		return nil
	}
	if ip, err := netip.ParseAddr(server); err == nil && ip.Zone() == "" {
		return nil
	}
	return refuseShare("server", "%q is not the name or address of a server (nas.example.com, 192.168.1.10): the folder has its own field", server)
}

// Options that make Docker mount something else than the share, or that change
// other mounts.
var otherMounts = words(`bind rbind move remount unbindable runbindable private rprivate shared rshared slave rslave`)

// checkOptions says what is wrong with the options without a field. taken gives
// those that have one, or that Marineris sets, with what to say of them. Only the
// name of an option is quoted: what follows may be a secret.
func checkOptions(options string, taken map[string]string) *FieldError {
	if options == "" {
		return nil
	}
	refuse := func(msg string, args ...any) *FieldError { return refuseShare("options", msg, args...) }
	for option := range strings.SplitSeq(options, ",") {
		name, value, _ := strings.Cut(option, "=")
		lower := strings.ToLower(name)
		switch {
		case option == "":
		case isPasswordName(name) || lower == "credentials" || lower == "cred":
			return refuse("%s cannot be given here: other options are not kept secret", lower)
		case !optionName.MatchString(name):
			return refuse("an option is a name, or name=value: separate them with commas, without a variable in a name")
		case taken[lower] != "":
			return refuse("%s cannot be given here: %s", name, taken[lower])
		case otherMounts[lower]:
			return refuse("%s cannot be used with a share", name)
		case strings.ContainsAny(value, " \t") || unseen.MatchString(value) || strings.Contains(cutVariables(value), "${"):
			return refuse("the value of %s cannot contain spaces, nor a variable with a comma", name)
		}
	}
	return nil
}

// optionList is Docker's "o": options separated by commas.
type optionList []string

func (l optionList) String() string { return strings.Join(l, ",") }

func (l optionList) index(names ...string) int {
	return slices.IndexFunc(l, func(option string) bool {
		name, _, _ := strings.Cut(option, "=")
		return slices.Contains(names, name)
	})
}

// set gives the option of one of these names another text, where it is, or adds
// it at the end. Without a text, it is removed.
func (l optionList) set(option string, names ...string) optionList {
	i := l.index(names...)
	switch {
	case i >= 0 && option == "":
		return slices.Delete(l, i, i+1)
	case i >= 0:
		l[i] = option
	case option != "":
		l = append(l, option)
	}
	return l
}

// setCommon writes what every kind of share has: read-only, nosuid and nodev, and
// the options without a field.
func (l optionList) setCommon(s, was Share) optionList {
	if s.Options != was.Options {
		for option := range strings.SplitSeq(was.Options, ",") {
			if i := slices.Index(l, option); i >= 0 {
				l = slices.Delete(l, i, i+1)
			}
		}
	}
	if s.ReadOnly != was.ReadOnly {
		option := ""
		if s.ReadOnly {
			option = "ro"
		}
		l = l.set(option, "ro", "rw")
	}
	l = l.set("nosuid", "nosuid").set("nodev", "nodev")
	if s.Options != was.Options && s.Options != "" {
		l = append(l, strings.Split(s.Options, ",")...)
	}
	return l
}

// setText writes a value among driver options, quoted as it was.
func setText(m *yaml.Node, key, value string) {
	style := yaml.DoubleQuotedStyle
	if was := mapGet(m, key); was != nil {
		if was.Value == value {
			return
		}
		style = quotesOf(was)
	} else if key == "type" {
		style = 0
	}
	mapSet(m, key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value, Style: style})
}
