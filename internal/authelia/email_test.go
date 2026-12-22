package authelia

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/photonring/marineris-server/internal/store"
)

func emailInput(change func(*store.ServerEmail)) Input {
	in := input()
	e := store.ServerEmail{Host: "smtp.example.com", Port: 465, Security: store.EmailTLS,
		Username: "server@example.com", Password: "sealed-text", Sender: `"Marineris" <server@example.com>`}
	change(&e)
	in.Settings.Email = &e
	return in
}

func TestRenderServerEmail(t *testing.T) {
	const want = `notifier:
    disable_startup_check: true
    smtp:
        address: ADDRESS
        sender: '"Marineris" <server@example.com>'
        tls:
            minimum_version: TLS1.2
        username: server@example.com
`
	for address, change := range map[string]func(*store.ServerEmail){
		"submissions://smtp.example.com:465": func(*store.ServerEmail) {},
		"smtp://smtp.example.com:587":        func(e *store.ServerEmail) { e.Security, e.Port = store.EmailSTARTTLS, 587 },
	} {
		cfg, _, err := Render(emailInput(change))
		if err != nil {
			t.Fatal(err)
		}
		if w := strings.Replace(want, "ADDRESS", address, 1); !strings.Contains(string(cfg), w) {
			t.Errorf("want:\n%s\ngot:\n%s", w, cfg)
		}
		if strings.Contains(string(cfg), "sealed-text") {
			t.Error("the password is in the configuration")
		}
		if !UsesSMTP(cfg) {
			t.Error("UsesSMTP: false with a Server e-mail")
		}
	}
	cfg, _, err := Render(input())
	if err != nil {
		t.Fatal(err)
	}
	if UsesSMTP(cfg) {
		t.Error("UsesSMTP: true without a Server e-mail")
	}
}

func TestRenderRefusesABadServerEmail(t *testing.T) {
	for field, change := range map[string]func(*store.ServerEmail){
		"host":     func(e *store.ServerEmail) { e.Host = "smtp.example.com:25/x" },
		"port":     func(e *store.ServerEmail) { e.Port = 0 },
		"security": func(e *store.ServerEmail) { e.Security = "none" },
		"username": func(e *store.ServerEmail) { e.Username = strings.Repeat("a", 513) },
		"sender":   func(e *store.ServerEmail) { e.Sender = "nobody" },
	} {
		_, _, err := Render(emailInput(change))
		var se *SettingsError
		if !errors.As(err, &se) || se.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
}

// A Server e-mail stored under older rules does not keep every other change
// from being applied; saving one follows today's.
func TestAStoredServerEmailStillRenders(t *testing.T) {
	for field, change := range map[string]func(*store.ServerEmail){
		"username": func(e *store.ServerEmail) { e.Username = "a:b" },
		"sender":   func(e *store.ServerEmail) { e.Sender = `"{Home}" <server@example.com>` },
	} {
		in := emailInput(change)
		if _, _, err := Render(in); err != nil {
			t.Errorf("%s: %v", field, err)
		}
		var se *SettingsError
		if err := ValidateServerEmail(*in.Settings.Email); !errors.As(err, &se) || se.Field != field {
			t.Errorf("%s saved: %v", field, err)
		}
	}
	accented := emailInput(func(e *store.ServerEmail) {
		e.Username, e.Sender = "josé@example.com", "=?utf-8?q?Th=C3=A9o=E2=80=99s_server?= <server@example.com>"
	})
	if err := ValidateServerEmail(*accented.Settings.Email); err != nil {
		t.Error(err)
	}
}

// The SMTP password file exists from the start, empty; nothing overwrites
// one that holds a password.
func TestEnsureSecretsKeepsTheSMTPPassword(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, SMTPPasswordFile)
	if err := EnsureSecrets(dir); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p); err != nil || len(b) != 0 {
		t.Fatalf("new file: %q %v", b, err)
	}
	if err := os.WriteFile(p, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EnsureSecrets(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "kept" {
		t.Fatalf("after a restart: %q", b)
	}
}
