package authelia

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func oneClient(t testing.TB) Client {
	t.Helper()
	_, hash, err := NewClientSecret()
	if err != nil {
		t.Fatal(err)
	}
	return Client{ID: "cloud", Name: "Cloud", SecretHash: hash, SecretMethod: SecretMethods[0], PKCE: true, Callbacks: []string{"https://cloud.example.com/cb"}}
}

// Nothing unchecked reaches the configuration, whoever calls Render.
func TestClientsAreCheckedAgain(t *testing.T) {
	for name, change := range map[string]func(*Client){
		"ID":                     func(c *Client) { c.ID = "a b" },
		"name":                   func(c *Client) { c.Name = "{{ env }}" },
		"secret in clear":        func(c *Client) { c.SecretHash = "$plaintext$secret" },
		"cut hash":               func(c *Client) { c.SecretHash = c.SecretHash[:40] },
		"no secret":              func(c *Client) { c.SecretHash = "" },
		"no way to send it":      func(c *Client) { c.SecretMethod = "none" },
		"Public with a secret":   func(c *Client) { c.Public, c.SecretMethod = true, "" },
		"Public without PKCE":    func(c *Client) { c.Public, c.PKCE, c.SecretHash, c.SecretMethod = true, false, "", "" },
		"no Callback address":    func(c *Client) { c.Callbacks = nil },
		"wrong Callback address": func(c *Client) { c.Callbacks = append(c.Callbacks, "https://*.example.com") },
	} {
		in := input()
		in.Clients = []Client{oneClient(t)}
		if _, _, err := Render(in); err != nil {
			t.Fatalf("precondition: %v", err)
		}
		change(&in.Clients[0])
		if _, _, err := Render(in); err == nil {
			t.Errorf("%s: rendered", name)
		}
		cfg, _, _ := Render(input())
		if _, err := SetClients(cfg, in.Clients); err == nil {
			t.Errorf("%s: set in an old configuration", name)
		}
	}
}

// Setting the clients of a configuration gives what rendering them does.
func TestSetClients(t *testing.T) {
	without, _, err := Render(input())
	if err != nil {
		t.Fatal(err)
	}
	in := input()
	in.Clients = []Client{oneClient(t)}
	with, _, err := Render(in)
	if err != nil {
		t.Fatal(err)
	}
	if UsesOIDC(without) || !UsesOIDC(with) {
		t.Fatalf("UsesOIDC: %v without a client, %v with one", UsesOIDC(without), UsesOIDC(with))
	}
	for name, tc := range map[string]struct {
		from    []byte
		clients []Client
		want    []byte
	}{
		"added": {without, in.Clients, with}, "removed": {with, nil, without}, "none": {without, nil, without}, "same": {with, in.Clients, with},
	} {
		if got, err := SetClients(tc.from, tc.clients); err != nil || !bytes.Equal(got, tc.want) {
			t.Errorf("%s: %v\n%s", name, err, got)
		}
	}
	if _, err := SetClients([]byte("a: ["), in.Clients); err == nil {
		t.Error("an unreadable configuration was accepted")
	}
}

// Authelia refuses to start with half of the keys: never write them.
func TestTheSecondFileNeedsBothSecrets(t *testing.T) {
	keys, err := NewOIDCKeys()
	if err != nil {
		t.Fatal(err)
	}
	file, err := RenderOIDCKeys(keys)
	if err != nil || !strings.Contains(string(file), keys.HMAC) || !strings.Contains(string(file), "BEGIN PRIVATE KEY") {
		t.Errorf("second file: %v", err)
	}
	for _, half := range []OIDCKeys{{}, {HMAC: keys.HMAC}, {Signing: keys.Signing}} {
		if _, err := RenderOIDCKeys(half); err == nil {
			t.Error("rendered without both secrets")
		}
	}
	if got := fmt.Sprint(ConfigFiles("/c.yml", ""), " ", ConfigFiles("/c.yml", "/s.yml")); got != "/c.yml /c.yml,/s.yml" {
		t.Errorf("files: %s", got)
	}
}
