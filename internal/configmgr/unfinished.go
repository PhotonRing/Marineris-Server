package configmgr

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/photonring/marineris-server/internal/secrets"
)

// Authelia reads its files when it starts, so they are installed before
// anyone knows whether it runs with them. An apply that stops in between
// (Marineris is stopped, the machine loses power) leaves files that prove
// nothing: the next apply must restart Authelia and check, even when it
// would write the same ones, and go back to the last files known to work.
//
// For that, those last good files are kept, sealed, from before the first new
// file is written until the new version is recorded or the old files run
// again. No such note means that the installed files are the good ones, as
// after an upgrade from 0.2.2.

// autheliaFiles are what Authelia reads when it starts.
type autheliaFiles struct {
	Config   []byte `json:"config"` // nil: there were none
	Users    []byte `json:"users"`
	Password []byte `json:"password"` // of the Server e-mail
	OIDC     []byte `json:"oidc"`     // second configuration file (authelia.OIDCFile)
}

const unfinishedCtx = "authelia-unfinished"

func (m *Manager) unfinishedPath() string {
	return filepath.Join(m.cfg.DataDir, "authelia-unfinished")
}

func (m *Manager) installedAuthelia() autheliaFiles {
	var f autheliaFiles
	f.Config, _ = os.ReadFile(filepath.Join(m.cfg.AutheliaDir(), autheliaConfigFile)) //nolint:gosec // path from process configuration
	f.Users, _ = os.ReadFile(filepath.Join(m.cfg.AutheliaDir(), autheliaUsersFile))   //nolint:gosec // path from process configuration
	f.Password, _ = secrets.ReadSecretFile(m.smtpPasswordPath())
	f.OIDC, _ = secrets.ReadSecretFile(m.oidcFilePath())
	return f
}

// goodAuthelia returns the last files known to work, and whether the
// installed ones are still to be checked.
func (m *Manager) goodAuthelia(installed autheliaFiles) (good autheliaFiles, unfinished bool) {
	sealed, err := secrets.ReadSecretFile(m.unfinishedPath())
	if errors.Is(err, os.ErrNotExist) {
		return installed, false
	}
	var b []byte
	if err == nil {
		b, err = m.box.Open(string(sealed), unfinishedCtx)
	}
	if err == nil {
		err = json.Unmarshal(b, &good)
	}
	if err != nil {
		m.log.Error("an apply of Authelia's configuration was interrupted, and its previous files cannot be read", "err", err)
		return autheliaFiles{}, true
	}
	return good, true
}

// beginAuthelia keeps the good files before others are installed.
func (m *Manager) beginAuthelia(good autheliaFiles) error {
	b, err := json.Marshal(good) //nolint:gosec // sealed below
	if err != nil {
		return err
	}
	sealed, err := m.box.Seal(b, unfinishedCtx)
	if err != nil {
		return err
	}
	return secrets.WriteSecretFile(m.unfinishedPath(), []byte(sealed), false)
}

// finishAuthelia: Authelia runs with the installed files.
func (m *Manager) finishAuthelia() {
	if err := os.Remove(m.unfinishedPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		m.log.Error("Authelia will be restarted once more at the next change", "err", err)
	}
}
