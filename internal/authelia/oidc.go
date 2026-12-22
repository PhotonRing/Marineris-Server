package authelia

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/secrets"
	"github.com/photonring/marineris-server/internal/validate"
)

// Client is an enabled OIDC client, as it is rendered.
type Client struct {
	ID, Name string
	// SecretHash is made by HashClientSecret.
	SecretHash string
	Callbacks  []string
	// Restricted: only its Subjects ("group:family", "user:lea") sign in; with
	// none, nobody does. Otherwise any User does.
	Restricted bool
	Subjects   []string
}

// policy is the name of the client's authorization policy. That of a Restricted
// one is its own: the prefix keeps it apart from Authelia's ("two_factor").
func (c Client) policy() string {
	if c.Restricted {
		return "client_" + c.ID
	}
	return "two_factor"
}

// policyDoc is the policy of a Restricted client: refused by default, two
// factors for its subjects. Authelia wants at least one rule: with no subject,
// it refuses every network.
func (c Client) policyDoc() m {
	rule := m{"policy": "two_factor", "subject": slices.Clone(c.Subjects)}
	if len(c.Subjects) == 0 {
		rule = m{"policy": "deny", "networks": []string{"0.0.0.0/0", "::/0"}}
	}
	return m{"default_policy": "deny", "rules": []m{rule}}
}

// consentDuration is how long a User's Consent is remembered.
const consentDuration = "1y"

func validateClient(c Client) error {
	if err := validate.ClientID(c.ID); err != nil {
		return fmt.Errorf("OIDC client %q: its ID %w", c.ID, err)
	}
	if err := validate.DisplayName(c.Name); err != nil {
		return fmt.Errorf("OIDC client %q: its name %w", c.ID, err)
	}
	if !strings.HasPrefix(c.SecretHash, hashPrefix) {
		return fmt.Errorf("OIDC client %q: no Client secret", c.ID)
	}
	if len(c.Callbacks) == 0 {
		return fmt.Errorf("OIDC client %q: no Callback address", c.ID)
	}
	for _, a := range c.Callbacks {
		if err := validate.CallbackAddress(a); err != nil {
			return fmt.Errorf("OIDC client %q: the Callback address %q %w", c.ID, a, err)
		}
	}
	for _, sub := range c.Subjects {
		if err := validSubject(sub); err != nil {
			return fmt.Errorf("OIDC client %q: subject %q: %w", c.ID, sub, err)
		}
	}
	return nil
}

// oidcDoc is the oidc section of the configuration. Authelia refuses one
// without clients. Its signing key and HMAC secret are in a file of their own
// (OIDCFile).
func oidcDoc(clients []Client) m {
	var list []m
	policies := m{}
	for _, c := range clients {
		if c.Restricted {
			policies[c.policy()] = c.policyDoc()
		}
		list = append(list, m{
			"client_id":                       c.ID,
			"client_name":                     c.Name,
			"client_secret":                   c.SecretHash,
			"public":                          false,
			"authorization_policy":            c.policy(),
			"consent_mode":                    "pre-configured",
			"pre_configured_consent_duration": consentDuration,
			"require_pkce":                    true,
			"pkce_challenge_method":           "S256",
			"redirect_uris":                   slices.Clone(c.Callbacks),
			"scopes":                          []string{"openid", "profile", "email", "groups"},
			"response_types":                  []string{"code"},
			"grant_types":                     []string{"authorization_code"},
			"token_endpoint_auth_method":      "client_secret_basic",
		})
	}
	doc := m{"clients": list}
	if len(policies) > 0 {
		doc["authorization_policies"] = policies
	}
	return doc
}

// UsesOIDC reports whether a rendered configuration has OIDC clients, and so
// needs the OIDCFile.
func UsesOIDC(config []byte) bool {
	var doc struct {
		IdentityProviders struct {
			OIDC struct {
				Clients []any `yaml:"clients"`
			} `yaml:"oidc"`
		} `yaml:"identity_providers"`
	}
	return yaml.Unmarshal(config, &doc) == nil && len(doc.IdentityProviders.OIDC.Clients) > 0
}

// OIDCFile is a second configuration file, in Authelia's secrets folder, with
// the signing key and the HMAC secret of its OIDC provider: they never enter
// configuration.yml, its previews or its history. Empty without an enabled
// OIDC client, because Authelia refuses them then; compose.yml and ConfigFiles
// leave out an empty one.
const OIDCFile = "oidc.yml"

// ConfigFiles is the value of Authelia's --config option: configuration.yml,
// and the second file when there is one.
func ConfigFiles(config, second string) string {
	if second == "" {
		return config
	}
	return config + "," + second
}

// OIDCKeys are the secrets of Authelia's OIDC provider.
type OIDCKeys struct {
	HMAC string `json:"hmac"`
	// Signing is the RSA private key ID tokens are signed with, in PEM.
	Signing string `json:"signing"`
}

// NewOIDCKeys generates them.
func NewOIDCKeys() (OIDCKeys, error) {
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		return OIDCKeys{}, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return OIDCKeys{}, err
	}
	return OIDCKeys{
		HMAC:    secrets.HexToken(48),
		Signing: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
	}, nil
}

// RenderOIDCKeys is the content of OIDCFile. Without an HMAC secret Authelia
// would start, and derive the key of its tokens from an empty one.
func RenderOIDCKeys(k OIDCKeys) ([]byte, error) {
	if len(k.HMAC) < 64 || k.Signing == "" {
		return nil, errors.New("the OIDC signing key or HMAC secret is missing")
	}
	b, err := yaml.Marshal(m{"identity_providers": m{"oidc": m{
		"hmac_secret": k.HMAC,
		"jwks":        []m{{"algorithm": "RS256", "use": "sig", "key": k.Signing}},
	}}})
	if err != nil {
		return nil, err
	}
	return append([]byte(generatedHeader), b...), nil
}

const (
	hashPrefix     = "$pbkdf2-sha512$"
	hashIterations = 310000 // Authelia's own
)

// NewClientSecret returns a Client secret of 256 random bits, in characters
// that need no encoding anywhere, and its hash.
func NewClientSecret() (secret, hash string, err error) {
	secret = secrets.Token(32)
	hash, err = HashClientSecret(secret)
	return secret, hash, err
}

// HashClientSecret hashes a Client secret in the form Authelia reads:
// PBKDF2-SHA512, with "." for "+" in the base64 parts.
func HashClientSecret(secret string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha512.New, secret, salt, hashIterations, 64)
	if err != nil {
		return "", err
	}
	enc := func(b []byte) string { return strings.ReplaceAll(base64.RawStdEncoding.EncodeToString(b), "+", ".") }
	return fmt.Sprintf("%s%d$%s$%s", hashPrefix, hashIterations, enc(salt), enc(key)), nil
}

// SetClients returns the configuration config with these OIDC clients instead
// of its own. Without any on either side, config is returned as it is.
func SetClients(config []byte, clients []Client) ([]byte, error) {
	if len(clients) == 0 && !UsesOIDC(config) {
		return config, nil
	}
	var doc m
	if err := yaml.Unmarshal(config, &doc); err != nil {
		return nil, fmt.Errorf("authelia: reading the configuration: %w", err)
	}
	delete(doc, "identity_providers")
	if len(clients) > 0 {
		for _, c := range clients {
			if err := validateClient(c); err != nil {
				return nil, err
			}
		}
		doc["identity_providers"] = m{"oidc": oidcDoc(clients)}
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return append([]byte(generatedHeader), out...), nil
}
