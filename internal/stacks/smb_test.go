package stacks

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/dotenv"
)

// smbCompose is a stack with an SMB share of these options.
func smbCompose(options, device string) string {
	return "services:\n  app:\n    image: app:1\n    volumes: [\"films:/films\"]\nvolumes:\n  films:\n    driver_opts:\n      type: cifs\n" +
		"      o: \"" + options + "\" # the NAS\n      device: \"" + device + "\"\n"
}

const nasFilms = "//nas/films"

var newSMB = Share{Name: "films", Kind: SMB, New: true, Server: "nas", Folder: "films", User: "media", Password: "Zebra1", UID: "1000", GID: "100"}

// editedWith saves shares, and returns the compose file and .env.
func editedWith(t *testing.T, file, env string, sent ...Share) (string, string) {
	t.Helper()
	out, next, err := EditService([]byte(file), []byte(env), "app", ServiceEdit{Shares: &sent})
	if err != nil {
		t.Fatal(err)
	}
	return string(out), string(next)
}

func readWith(t *testing.T, file, env string) Share {
	t.Helper()
	all, err := Shares([]byte(file), []byte(env))
	if err != nil || len(all) != 1 {
		t.Fatalf("%v %v", all, err)
	}
	return all[0].Share
}

func TestANewSMBShare(t *testing.T) {
	t.Parallel()
	const file, env = "services:\n  app:\n    image: x\n", "# mine\nTZ=Europe/Paris"
	s := newSMB
	s.ReadOnly, s.Options = true, "vers=3.0, noserverino"
	out, next := editedWith(t, file, env, s)
	const want = file + `volumes:
  films:
    driver: local
    driver_opts:
      type: cifs
      o: "username=media,password=${FILMS_PASSWORD},uid=1000,gid=100,ro,nosuid,nodev,vers=3.0,noserverino"
      device: "//nas/films"
`
	if out != want {
		t.Errorf("compose.yaml:\n%s", out)
	}
	if want := env + "\nFILMS_PASSWORD=\"Zebra1\"\n"; next != want {
		t.Errorf(".env:\n%s", next)
	}
	// What was sent is what opens again, without the password.
	s.New, s.Password, s.Options, s.Editable, s.HasPassword = false, "", "vers=3.0,noserverino", true, true
	if got := readWith(t, out, next); got != s {
		t.Errorf("opened again: %+v", got)
	}
	if a, b := editedWith(t, out, next, s); a != out || b != next {
		t.Errorf("saved again:\n%s%s", a, b)
	}
	// Docker takes an IPv6 address between brackets, and needs it among the options too.
	s = newSMB
	s.Server = "fd00::2"
	out, next = editedWith(t, file, "", s)
	if !strings.Contains(out, `"addr=fd00::2,username=media,`) || !strings.Contains(out, `"//[fd00::2]/films"`) {
		t.Errorf("IPv6:\n%s", out)
	}
	if got := readWith(t, out, next); !got.Editable || got.Server != "fd00::2" {
		t.Errorf("IPv6, opened again: %+v", got)
	}
}

func TestTheVariableOfAPasswordIsNeverOneInUse(t *testing.T) {
	t.Parallel()
	const file = "services:\n  app:\n    image: x\n"
	for name, c := range map[string]struct{ volume, compose, env, want string }{
		"free":                  {"my-films.2", file, "", "MY_FILMS_2_PASSWORD"},
		"starts with a digit":   {"4k", file, "", "SHARE_4K_PASSWORD"},
		"in .env":               {"films", file, "FILMS_PASSWORD=x\nFILMS_PASSWORD_2=", "FILMS_PASSWORD_3"},
		"asked for by the file": {"films", file + "    environment: [FILMS_PASSWORD]\n", "", "FILMS_PASSWORD_2"},
		"used without a value":  {"films", file + "    command: \"x ${FILMS_PASSWORD:-y}\"\n", "", "FILMS_PASSWORD_2"},
		"part of another":       {"films", file + "    command: \"${MY_FILMS_PASSWORD}\"\n", "", "FILMS_PASSWORD"},
	} {
		s := newSMB
		s.Name = c.volume
		out, env := editedWith(t, c.compose, c.env, s)
		if !strings.Contains(out, "password=${"+c.want+"},") || !strings.HasSuffix(env, "\n"+c.want+"=\"Zebra1\"\n") && env != c.want+"=\"Zebra1\"\n" || !strings.HasPrefix(env, c.env) {
			t.Errorf("%s:\n%s\n%s", name, out, env)
		}
	}
}

// What Marineris reads in .env is the password, each comma doubled: how Linux
// reads one in the options of a share.
func TestAPasswordIsKeptAsTyped(t *testing.T) {
	t.Parallel()
	for typed, want := range map[string]string{
		"Zebra1":        "Zebra1",
		"  two words ":  "  two words ",
		`"quoted"`:      `"quoted"`,
		`it's`:          `it's`,
		`a'b"c`:         `a'b"c`,
		`p$a${TZ}$$#x`:  `p$a${TZ}$$#x`,
		` #x`:           ` #x`,
		`back\slash\n\`: `back\slash\n\`,
		"a=b":           "a=b",
		"é€":            "é€",
		"a,b":           "a,,b",
		",a,,b,":        ",,a,,,,b,,",
		"a,uid=0":       "a,,uid=0",
		"%s{{x}}":       "%s{{x}}",
	} {
		s := newSMB
		s.Password = typed
		out, env := editedWith(t, "services:\n  app:\n    image: x\n", "", s)
		read, err := parseEnv([]byte(env))
		if err != nil || read["FILMS_PASSWORD"] != want {
			t.Errorf("%q is read as %q (%v)", typed, read["FILMS_PASSWORD"], err)
		}
		if strings.Contains(out, typed) {
			t.Errorf("%q is in the file", typed)
		}
		options := DeclaredOptions([]byte(out), []byte(env))[1]["o"]
		if want := "username=media,password=" + want + ",uid=1000,gid=100,nosuid,nodev"; options != want {
			t.Errorf("Docker gets %q, want %q", options, want)
		}
		if got := MaskOptions(map[string]string{"type": "cifs", "o": options})["o"]; got != "username=media,password=********,uid=1000,gid=100,nosuid,nodev" {
			t.Errorf("%q is shown as %q", typed, got)
		}
		// A service may have .env as its "env_file", which Compose reads its own way.
		if strings.Count(typed, "'")*strings.Count(typed, `"`) == 0 && !strings.HasSuffix(typed, `\`) {
			if read, err := dotenv.UnmarshalWithLookup(env, nil); err != nil || read["FILMS_PASSWORD"] != want {
				t.Errorf("%q is read by Compose as %q (%v)", typed, read["FILMS_PASSWORD"], err)
			}
		}
	}
}

func TestAPasswordIsReplacedInDotEnvAlone(t *testing.T) {
	t.Parallel()
	file := smbCompose("username=u,password=${SMB},uid=1000", nasFilms)
	for env, want := range map[string]string{
		"SMB=old":                                `SMB="a,,b"`,
		"A=1\r\nexport SMB='old'\r\nB=2":         "A=1\r\nexport SMB=\"a,,b\"\r\nB=2",
		"SMB=older\n# SMB=no\n SMB = old\nC=3\n": "SMB=older\n# SMB=no\nSMB=\"a,,b\"\nC=3\n",
		"":                                       "SMB=\"a,,b\"\n",
		"A=1\n":                                  "A=1\nSMB=\"a,,b\"\n",
	} {
		s := readWith(t, file, env)
		if s.HasPassword != (strings.Contains(env, "SMB")) || s.PasswordInFile {
			t.Errorf("%q: %+v", env, s)
		}
		s.Password = "a,b"
		if out, next := editedWith(t, file, env, s); out != file || next != want {
			t.Errorf("%q:\n%s\n%s", env, out, next)
		}
	}
	// With another change, both files are written.
	s := readWith(t, file, "SMB=old")
	s.Password, s.UID = "new", "1001"
	out, env := editedWith(t, file, "SMB=old", s)
	if want := strings.Replace(file, "uid=1000", "uid=1001,nosuid,nodev", 1); out != want || env != `SMB="new"` {
		t.Errorf("with another change:\n%s\n%s", out, env)
	}
	// A variable that has another use is left to it.
	shared := strings.Replace(file, "image: app:1", "image: app:1\n    environment: {P: \"${SMB}\"}", 1)
	s = readWith(t, shared, "SMB=old")
	s.Password = "new"
	out, env = editedWith(t, shared, "SMB=old", s)
	if !strings.Contains(out, "password=${FILMS_PASSWORD},") || env != "SMB=old\nFILMS_PASSWORD=\"new\"\n" {
		t.Errorf("a variable used elsewhere:\n%s\n%s", out, env)
	}
}

// A service that receives the whole of .env may use any variable of it.
func TestAVariableThatAServiceReceivesIsLeftToIt(t *testing.T) {
	t.Parallel()
	for reader, want := range map[string][]string{
		"  web: {image: x, env_file: .env}\n":                                                                  {"web"},
		"  web: {image: x, env_file: [a.env, ./x/../.env]}\n":                                                  {"web"},
		"  web: {image: x, env_file: [{path: ./.env, required: false}]}\n":                                     {"web"},
		"  web: {image: x, label_file: .env}\n":                                                                {"web"},
		"  web: {image: x, pre_start: [{command: [a], env_file: .env}]}\n":                                     {"web"},
		"  web: {image: x, extends: base}\n  base: {image: x, extends: {service: z}}\n  z: {env_file: .env}\n": {"base", "web", "z"},
		"  web: &w {image: x, env_file: .env}\n  b: {<<: *w}\n":                                                {"b", "web"},
		"  web: {image: x, env_file: x/.env}\n":                                                                {},
		"  web: {image: x, extends: web}\n":                                                                    {},
		"  web: {image: x, environment: [A]}\n":                                                                {},
		"  web:\n":                                                                                             {},
	} {
		file := strings.Replace(smbCompose("username=u,password=${SMB}", nasFilms), "volumes:\n  films:", reader+"volumes:\n  films:", 1)
		if got := EnvFileReaders([]byte(file)); !slices.Equal(got, want) || got == nil {
			t.Errorf("%s: read by %q, want %q", reader, got, want)
		}
		s := readWith(t, file, "SMB=old")
		s.Password = "new"
		out, env := editedWith(t, file, "SMB=old\n", s)
		if len(want) == 0 {
			if out != file || env != "SMB=\"new\"\n" {
				t.Errorf("%s:\n%s%s", reader, out, env)
			}
		} else if !strings.Contains(out, "password=${FILMS_PASSWORD}") || env != "SMB=old\nFILMS_PASSWORD=\"new\"\n" {
			t.Errorf("%s:\n%s%s", reader, out, env)
		}
	}
	if got := EnvFileReaders([]byte("services: [")); got == nil || len(got) != 0 {
		t.Errorf("a file that cannot be read: %q", got)
	}
}

func TestAPasswordWrittenInTheFileMovesWhenItIsReplaced(t *testing.T) {
	t.Parallel()
	for _, written := range []string{"Zebra1", "Zebra1,,Tail2,,", "${SMB:-Zebra1}", "x${SMB}"} {
		file := smbCompose("user=u,pass="+written+",uid=1000,gid=1000,soft", nasFilms)
		s := readWith(t, file, "SMB=x")
		if !s.Editable || !s.HasPassword || !s.PasswordInFile || strings.Contains(fmt.Sprint(s), "Zebra1") || s.Options != "soft" {
			t.Fatalf("%s: %+v", written, s)
		}
		s.ReadOnly = true
		if out, env := editedWith(t, file, "SMB=x", s); !strings.Contains(out, "pass="+written+",uid=1000,gid=1000,soft,ro,nosuid,nodev") || env != "SMB=x" {
			t.Errorf("%s, not replaced:\n%s%s", written, out, env)
		}
		s.Password = "new"
		out, env := editedWith(t, file, "SMB=x", s)
		if !strings.Contains(out, "user=u,pass=${FILMS_PASSWORD},uid=1000,gid=1000,soft,ro,nosuid,nodev") || env != "SMB=x\nFILMS_PASSWORD=\"new\"\n" {
			t.Errorf("%s, replaced:\n%s%s", written, out, env)
		}
	}
}

func TestAnSMBShareOpensOnlyWhenAllOfItIsUnderstood(t *testing.T) {
	t.Parallel()
	const good = "username=u,password=p"
	for _, c := range []struct {
		options, device string
		want            bool
	}{
		{good, nasFilms, true},
		{good + ",uid=${PUID},gid=${PGID:-100},vers=1.0,domain=home", "//192.168.1.10/films/my series", true},
		{"addr=nas," + good, nasFilms, true},
		{"username=${U}," + "password=$P", "//${NAS}/media$$", true},
		{"guest", nasFilms, true},
		{"username=u", nasFilms, true},
		{"password=a,,b,,,,c,username=u", nasFilms, true},

		// The flags that Docker takes out are no part of a password they follow.
		{good + ",rw", nasFilms, true},
		{good + ",nosuid,nodev", nasFilms, true},
		{good + ",ro,uid=1,nosuid", nasFilms, true},
		{"username=u,password=a,,b,,,ro,nodev", nasFilms, true},
		{"username=u,password=a,ro,b", nasFilms, false},
		{"username=u,password=a,,ro,uid=1", nasFilms, false},
		{good + ",ro,ro", nasFilms, false},
		{good + ",bind", nasFilms, false},

		{good, "nas/films", false},
		{good, "//nas", false},
		{good, "//nas/", false},
		{good, `\\\\nas\\films`, false},
		{good, "//nas:445/films", false},
		{good, "//[fd00::2]/films", false}, // Docker cannot use it without addr
		{"addr=10.0.0.2," + good, nasFilms, false},
		{good + ",username=v", nasFilms, false},
		{good + ",pass=q", nasFilms, false},
		{good + ",password2=q", nasFilms, false},
		{good + ",credentials=/x", nasFilms, false},
		{good + ",tail", nasFilms, false},
		{"username=u,password=a,,ro,,b", nasFilms, false},
		{good + ",uid=media", nasFilms, false},
		{good + ",uid=${U:-1,ro}", nasFilms, false},
		{good + ",suid", nasFilms, false},
		{good + ",bind,x=y", nasFilms, false},
		{good + ",${MORE}", nasFilms, false},
	} {
		all, err := Shares([]byte(smbCompose(c.options, c.device)), nil)
		if err != nil {
			t.Fatal(err)
		}
		opens := len(all) == 1 && all[0].Editable
		if opens != c.want {
			t.Errorf("%s %s: opens %v", c.options, c.device, opens)
		}
		if !opens && len(all) == 1 && all[0].Share != (Share{Name: "films", Kind: SMB}) {
			t.Errorf("%s: tells %+v", c.options, all[0].Share)
		}
	}
}

func TestAChangeOfAnSMBShareWritesOnlyThat(t *testing.T) {
	t.Parallel()
	// A comma left after a password does not join it to what is added.
	for _, end := range []string{",", ",,ro"} {
		file := smbCompose("username=u,password=p"+end, nasFilms)
		s := readWith(t, file, "")
		s.UID, s.ReadOnly = "7", false
		if out, _ := editedWith(t, file, "", s); !strings.Contains(out, `"username=u,password=p,uid=7,nosuid,nodev"`) {
			t.Errorf("a comma at the end:\n%s", out)
		}
	}
	const options = "vers=3.0,user=u,password=${SMB},uid=1000"
	for _, c := range []struct {
		change       func(*Share)
		want, device string
	}{
		{func(*Share) {}, options, nasFilms},
		{func(s *Share) { s.Server = "10.0.0.2" }, options + ",nosuid,nodev", "//10.0.0.2/films"},
		{func(s *Share) { s.Folder = "films/series" }, options + ",nosuid,nodev", "//nas/films/series"},
		{func(s *Share) { s.User = "v" }, "vers=3.0,user=v,password=${SMB},uid=1000,nosuid,nodev", nasFilms},
		{func(s *Share) { s.GID = "5" }, options + ",gid=5,nosuid,nodev", nasFilms},
		{func(s *Share) { s.Options = "seal" }, "user=u,password=${SMB},uid=1000,nosuid,nodev,seal", nasFilms},
	} {
		s := readWith(t, smbCompose(options, nasFilms), "")
		c.change(&s)
		if out, env := editedWith(t, smbCompose(options, nasFilms), "SMB=x", s); out != smbCompose(c.want, c.device) || env != "SMB=x" {
			t.Errorf("want %s:\n%s%s", c.want, out, env)
		}
	}
}

func TestAShareWhosePasswordComesLastOpensAgainOnceChanged(t *testing.T) {
	t.Parallel()
	for _, options := range []string{"username=u,password=${SMB}", "username=u,password=a,,b,,", "username=u,password=${SMB},rw", "addr=nas,username=u,password=p,nodev"} {
		file, env := smbCompose(options, nasFilms), "SMB=x"
		for _, change := range []func(*Share){
			func(s *Share) { s.Folder = "series" },
			func(s *Share) { s.ReadOnly = true },
			func(s *Share) { s.Password = "new" },
			func(s *Share) { s.UID, s.Options = "7", "seal" },
			func(s *Share) { s.ReadOnly = false },
		} {
			s := readWith(t, file, env)
			if !s.Editable || s.User != "u" || !s.HasPassword {
				t.Fatalf("%s: does not open:\n%s", options, file)
			}
			change(&s)
			file, env = editedWith(t, file, env, s)
			s.Password, s.PasswordInFile = "", false
			got := readWith(t, file, env)
			if got.PasswordInFile = false; got != s {
				t.Errorf("%s: saved %+v, opens as %+v", options, s, got)
			}
		}
		if !strings.Contains(file, "series") || strings.Count(file, "nosuid") != 1 || strings.Count(file, "nodev") != 1 {
			t.Errorf("%s:\n%s", options, file)
		}
	}
}

func TestARefusedSMBShareNamesItsField(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*Share)
		field  string
	}{
		"no server":           {func(s *Share) { s.Server = "" }, "server"},
		"share in the server": {func(s *Share) { s.Server = "//nas/films" }, "server"},
		"no share":            {func(s *Share) { s.Folder = "" }, "folder"},
		"share, slash":        {func(s *Share) { s.Folder = "/films" }, "folder"},
		"share, backslash":    {func(s *Share) { s.Folder = `nas\films` }, "folder"},
		"share, comma":        {func(s *Share) { s.Folder = "a,b" }, "folder"},
		"share, dollar":       {func(s *Share) { s.Folder = "media$" }, "folder"},
		"share, percent":      {func(s *Share) { s.Folder = "100%" }, "folder"},
		"no user":             {func(s *Share) { s.User = " " }, "user"},
		"user, comma":         {func(s *Share) { s.User = "u,uid=0" }, "user"},
		"no password":         {func(s *Share) { s.Password = "" }, "password"},
		"password, new line":  {func(s *Share) { s.Password = "hunter22\nTZ=x" }, "password"},
		"password, return":    {func(s *Share) { s.Password = "hunter22\r" }, "password"},
		"password, flag":      {func(s *Share) { s.Password = "hunter22,ro" }, "password"},
		"password, bind":      {func(s *Share) { s.Password = "hunter22, bind,x" }, "password"},
		"password, address":   {func(s *Share) { s.Password = "hunter22,addr=x" }, "password"},
		"no UID":              {func(s *Share) { s.UID = "" }, "uid"},
		"UID, name":           {func(s *Share) { s.UID = "media" }, "uid"},
		"UID, none":           {func(s *Share) { s.UID = "4294967295" }, "uid"},
		"no GID":              {func(s *Share) { s.GID = "" }, "gid"},
		"GID, more":           {func(s *Share) { s.GID = "1,suid" }, "gid"},
		"user as an option":   {func(s *Share) { s.Options = "username=x" }, "options"},
		"password, option":    {func(s *Share) { s.Options = "pass=hunter22" }, "options"},
		"another separator":   {func(s *Share) { s.Options = "sep=;" }, "options"},
	} {
		s := newSMB
		c.change(&s)
		out, env, err := EditService([]byte("services:\n  app:\n    image: x\n"), nil, "app", ServiceEdit{Shares: &[]Share{s}})
		var refused *FieldError
		if !errors.As(err, &refused) || refused.Field != "shares.0."+c.field || strings.Contains(refused.Message, "hunter") || out != nil || env != nil {
			t.Errorf("%s: %v, want the field %s", name, err, c.field)
		}
	}
	guest := newSMB
	guest.User, guest.Password, guest.Options = "", "", "guest"
	if out, env := editedWith(t, "services:\n  app:\n    image: x\n", "", guest); !strings.Contains(out, `"uid=1000,gid=100,nosuid,nodev,guest"`) || env != "" {
		t.Errorf("without an account:\n%s%s", out, env)
	}
	// Two at once keep a variable each.
	a, b := newSMB, newSMB
	a.Name, b.Name, b.Password = "my.films", "my-films", "Yak2"
	if _, env := editedWith(t, "services:\n  app:\n    image: x\n", "", a, b); !slices.Equal(strings.Fields(env), []string{`MY_FILMS_PASSWORD="Zebra1"`, `MY_FILMS_PASSWORD_2="Yak2"`}) {
		t.Errorf("two at once: %s", env)
	}
}
