package stacks

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

// What the form of a share writes in compose.yaml and .env is what it reads there
// afterwards, whatever is typed, or it is refused. Docker gets the password as typed,
// each comma doubled, and what is shown of the options does not hold it.
func FuzzAShareIsReadAsItWasWritten(f *testing.F) {
	f.Add("nas", "films", "media", "Zebra1", "1000", "100", "vers=3.0,seal", true)
	f.Add("fd00::2", "films/my series", "${U}", " a,b,,\"c' $x#\\ ", "${PUID}", "0", "", false)
	f.Add("${NAS:-10.0.0.2}", "media$$", "u=v", ",a,uid=0,", "1", "1", "guest", false)
	f.Add("${NAS:-a/b}", "films", "u", "x", "1", "1", "", false)
	f.Add("nas", "films", "u", "x", "1", "1", "nosharesock, soft", true)
	f.Fuzz(func(t *testing.T, server, folder, user, typed, uid, gid, options string, readOnly bool) {
		const file, dotEnv = "services:\n  app:\n    image: x\n", "TZ=Europe/Paris\n"
		if !utf8.ValidString(strings.Join([]string{server, folder, user, typed, uid, gid, options}, " ")) {
			return // a request holds none
		}
		sent := Share{Name: "films", New: true, Server: server, Folder: folder, ReadOnly: readOnly, Options: options}
		for _, kind := range []ShareKind{SMB, NFS} {
			s := sent
			if s.Kind = kind; kind == SMB {
				s.User, s.Password, s.UID, s.GID = user, typed, uid, gid
			} else {
				s.Version = "4"
			}
			out, env, err := EditService([]byte(file), []byte(dotEnv), "app", ServiceEdit{Shares: &[]Share{s}})
			var refused *FieldError
			if errors.As(err, &refused) {
				continue
			}
			if err != nil {
				t.Fatalf("%+v: %v", s, err)
			}
			if !strings.HasPrefix(string(out), file) || !strings.HasPrefix(string(env), dotEnv) {
				t.Fatalf("the rest changed:\n%s%s", out, env)
			}
			all, err := Shares(out, env)
			if err != nil || len(all) != 1 {
				t.Fatalf("read back: %v, %v\n%s", all, err, out)
			}
			want := s.trimmed()
			want.New, want.Editable, want.HasPassword, want.Password = false, true, s.Password != "", ""
			if got := all[0].Share; got != want {
				t.Fatalf("read back as\n%+v, want\n%+v\n%s%s", got, want, out, env)
			}
			if again, sameEnv, err := EditService(out, env, "app", ServiceEdit{Shares: &[]Share{want}}); err != nil || !bytes.Equal(again, out) || !bytes.Equal(sameEnv, env) {
				t.Fatalf("saved again: %v\n%s%s", err, again, sameEnv)
			}
			if s.Password == "" {
				continue
			}
			variables, err := parseEnv(env)
			if err != nil || variables["FILMS_PASSWORD"] != smbPassword(s.Password) {
				t.Fatalf("the password %q is read as %q, %v", s.Password, variables["FILMS_PASSWORD"], err)
			}
			declared := DeclaredOptions(out, env)
			if declared[0]["o"] == declared[1]["o"] {
				continue // a variable such as ${0}: the file does not load
			}
			_, found := maskOption(map[string]string{"type": "cifs"}, "o", declared[1]["o"])
			if len(found) != 1 || found[0].whole != smbPassword(s.Password) {
				t.Fatalf("the password %q is found as %q in\n%s%s", s.Password, found, out, env)
			}
		}
	})
}
