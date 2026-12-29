//go:build integration

package integration

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// alertsReachAMailbox runs a mail server (Mailpit) that asks for encryption and a
// password. Marineris sends it a test through each kind of encryption, then a
// service crashes and is started again: the mailbox gets both messages. The only
// Administrator has no address: they go to the certificates' one.
func alertsReachAMailbox(t *testing.T, a *api, secret string) {
	const (
		stack   = "it-mailed"
		mailbox = "marineris-it-mail"
		host    = "smtp." + zone
	)
	certificate, key := selfSigned(t, host)
	folder := filepath.Join(os.Getenv("IT_CERTS"), "mail")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(folder) })
	for name, content := range map[string][]byte{"cert.pem": certificate, "key.pem": key} {
		if err := os.WriteFile(filepath.Join(folder, name), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	trust(t, certificate)
	freshStepUp(t, a, secret)

	remove := func() { docker(t, "rm", "-f", "-v", mailbox) }
	t.Cleanup(remove)
	t.Cleanup(func() { _, _, _ = a.do("DELETE", "/api/config/email", nil) })
	run := func(encryption string) {
		t.Helper()
		remove()
		docker(t, "run", "-d", "--name", mailbox, "--network", "marineris_outbound", "--network-alias", host, "-v", folder+":/certs:ro",
			"-e", "MP_SMTP_AUTH=server:it-smtp-password", "axllent/mailpit:v1.35.1",
			"--smtp", "0.0.0.0:2525", "--smtp-tls-cert", "/certs/cert.pem", "--smtp-tls-key", "/certs/key.pem", encryption)
	}
	type message struct {
		ID, Subject, Text string
		From              struct{ Address string }
		To                []struct{ Address string }
	}
	// received waits for the message that says each of these.
	received := func(what string, says ...string) {
		t.Helper()
		waitFor(t, what+" in the mailbox", 3*time.Minute, func() error {
			var list struct{ Messages []message }
			raw := docker(t, "exec", mailbox, "wget", "-qO-", "http://127.0.0.1:8025/api/v1/messages")
			if err := json.Unmarshal([]byte(raw), &list); err != nil {
				return fmt.Errorf("%w: %s", err, raw)
			}
		next:
			for _, m := range list.Messages {
				if err := json.Unmarshal([]byte(docker(t, "exec", mailbox, "wget", "-qO-", "http://127.0.0.1:8025/api/v1/message/"+m.ID)), &m); err != nil {
					return err
				}
				m.Text = strings.ReplaceAll(m.Text, "\r\n", "\n")
				for _, s := range says {
					if !strings.Contains(m.Subject+"\n"+m.Text, s) {
						continue next
					}
				}
				if m.From.Address != "server@"+zone || len(m.To) != 1 || m.To[0].Address != "it@"+zone {
					t.Errorf("%s went from %v to %v", what, m.From, m.To)
				}
				t.Logf("%s: %q\n%s", what, m.Subject, m.Text)
				return nil
			}
			return fmt.Errorf("no message says %q: %s", says, raw)
		})
	}

	for _, kind := range []struct{ security, asks string }{{"tls", "--smtp-require-tls"}, {"starttls", "--smtp-require-starttls"}} {
		run(kind.asks)
		a.must("PUT", "/api/config/email", map[string]any{"host": host, "port": 2525, "security": kind.security,
			"username": "server", "password": "it-smtp-password", "sender": "server@" + zone})
		waitFor(t, "a test e-mail with "+kind.security, time.Minute, func() error {
			if status, body, raw := a.do("POST", "/api/config/email/test", nil); status != 200 || body["ok"] != true {
				return fmt.Errorf("%d %s", status, raw)
			}
			return nil
		})
		received("the test with "+kind.security, "Test e-mail")
	}

	a.must("PUT", "/api/alerts/settings", map[string]any{"critical_to": []string{"email"}})
	a.must("POST", "/api/stacks", map[string]any{"name": stack, "compose": `services:
  app:
    image: busybox:1.37.0
    command: [sh, -c, "rm -f /tmp/crash; until [ -e /tmp/crash ]; do sleep 1; done; exit 3"]
    stop_grace_period: 1s
`})
	a.must("POST", "/api/stacks/"+stack+"/deploy", nil)
	waitFor(t, "a service that has run", time.Minute, func() error {
		if state := strings.TrimSpace(docker(t, "inspect", "--format", "{{.State.Running}}", stack+"-app-1")); state != "true" {
			return fmt.Errorf("running: %s", state)
		}
		return nil
	})
	time.Sleep(12 * time.Second) // a round has seen it
	docker(t, "exec", stack+"-app-1", "touch", "/tmp/crash")
	received("the Alert", "Critical: Service stopped\napp of "+stack+": exit code 3\nSince ")
	docker(t, "start", stack+"-app-1")
	received("its end", "Resolved: Service stopped\napp of "+stack+"\nFrom ")
	email := a.must("GET", "/api/alerts/settings", nil)["email"].(map[string]any)
	if email["last_success_at"] == nil {
		t.Errorf("the settings show %v", email)
	}

	freshStepUp(t, a, secret)
	a.must("DELETE", "/api/config/email", nil)
	a.must("DELETE", "/api/stacks/"+stack+"?volumes=true", nil)
}

// selfSigned is the certificate of a server that signs its own, and its key.
func selfSigned(t *testing.T, host string) (certificate, key []byte) {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &private.PublicKey, private)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalECPrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	pemOf := func(kind string, b []byte) []byte {
		var out bytes.Buffer
		if err := pem.Encode(&out, &pem.Block{Type: kind, Bytes: b}); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	return pemOf("CERTIFICATE", der), pemOf("EC PRIVATE KEY", raw)
}
