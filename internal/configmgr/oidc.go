package configmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/photonring/marineris-server/internal/authelia"
	"github.com/photonring/marineris-server/internal/secrets"
	"github.com/photonring/marineris-server/internal/store"
)

// ChangeOIDCClients applies a change to the OIDC clients, then stores it once
// Authelia runs with it: a refused or interrupted change leaves nothing behind.
// next returns the clients as they will be, from those stored (which it must not
// modify); its error stops the change before anything is applied. save stores
// the change.
func (m *Manager) ChangeOIDCClients(ctx context.Context, actor, reason string,
	next func([]*store.OIDCClient) ([]*store.OIDCClient, error), save func(context.Context) error) error {
	return m.saveAuthelia(ctx, actor, reason, autheliaChange{clients: next}, save)
}

// renderedClients are the clients Authelia is given: the enabled ones.
func renderedClients(all []*store.OIDCClient) []authelia.Client {
	var out []authelia.Client
	for _, c := range all {
		if c.Enabled {
			out = append(out, authelia.Client{
				ID: c.ClientID, Name: c.Name, Callbacks: c.Callbacks,
				Public: c.Public, SecretHash: c.SecretHash, SecretMethod: c.SecretMethod,
				PKCE: c.PKCE, IDTokenClaims: c.IDTokenClaims, RefreshTokens: c.RefreshTokens,
				Restricted: c.Auth == store.AuthRestricted, Subjects: c.AllowList.Subjects(),
			})
		}
	}
	slices.SortFunc(out, func(a, b authelia.Client) int { return strings.Compare(a.ID, b.ID) })
	return out
}

const oidcKeysCtx = "oidc-keys"

// oidcKeys returns the signing key and HMAC secret of the OIDC provider. They
// are generated when the first client is applied, and never change.
func (m *Manager) oidcKeys(ctx context.Context) (authelia.OIDCKeys, error) {
	var keys authelia.OIDCKeys
	sealed, err := m.store.OIDCKeys(ctx)
	if errors.Is(err, store.ErrNotFound) {
		if keys, err = authelia.NewOIDCKeys(); err != nil {
			return keys, err
		}
		b, err := json.Marshal(keys)
		if err != nil {
			return keys, err
		}
		if sealed, err = m.box.Seal(b, oidcKeysCtx); err != nil {
			return keys, err
		}
		return keys, m.store.CreateOIDCKeys(ctx, sealed)
	}
	if err != nil {
		return keys, err
	}
	b, err := m.box.Open(sealed, oidcKeysCtx)
	if err != nil {
		return keys, fmt.Errorf("cannot decrypt the OIDC signing key: %w", err)
	}
	return keys, json.Unmarshal(b, &keys)
}

// oidcFile is what Authelia's second configuration file must hold next to cfg:
// empty without clients, because Authelia refuses its content then.
func (m *Manager) oidcFile(ctx context.Context, cfg []byte) ([]byte, error) {
	if !authelia.UsesOIDC(cfg) {
		return nil, nil
	}
	keys, err := m.oidcKeys(ctx)
	if err != nil {
		return nil, err
	}
	return authelia.RenderOIDCKeys(keys)
}

func (m *Manager) oidcFilePath() string {
	return filepath.Join(m.cfg.AutheliaSecrets(), authelia.OIDCFile)
}

// autheliaConfigFiles is the --config option of Authelia's commands in a
// container that mounts the installed files at /config and /secrets, as
// compose.yml sets it for Authelia itself.
func (m *Manager) autheliaConfigFiles() string {
	second := ""
	if b, err := secrets.ReadSecretFile(m.oidcFilePath()); err == nil && len(b) > 0 {
		second = "/secrets/" + authelia.OIDCFile
	}
	return authelia.ConfigFiles("/config/"+autheliaConfigFile, second)
}

// errOldCompose: Authelia's container never reads the second configuration
// file, because compose.yml is older than Marineris.
var errOldCompose = errors.New("Authelia's container does not read the file with the OIDC signing key: update compose.yml to the one of this version of Marineris, run \"docker compose up -d\", then try again") //nolint:staticcheck // Authelia is a name

// checkCompose returns errOldCompose when Authelia's container is known not to
// read the second configuration file. One that cannot be inspected passes.
func (m *Manager) checkCompose(ctx context.Context) error {
	d, err := m.docker.Inspect(ctx, m.cfg.AutheliaContainer)
	if err != nil || strings.Contains(strings.Join(d.Command, " "), authelia.OIDCFile) {
		return nil
	}
	return errOldCompose
}

// explainOldCompose adds errOldCompose to err, the reason Authelia does not
// run, when it applies: the container could not be inspected before.
func (m *Manager) explainOldCompose(ctx context.Context, err error) error {
	if old := m.checkCompose(context.WithoutCancel(ctx)); old != nil {
		return fmt.Errorf("%w (%w)", old, err)
	}
	return err
}
