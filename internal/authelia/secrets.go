package authelia

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/photonring/marineris-server/internal/secrets"
)

// Secret files read by Authelia through *_FILE environment variables.
var secretFiles = map[string]string{
	"AUTHELIA_IDENTITY_VALIDATION_RESET_PASSWORD_JWT_SECRET_FILE": "jwt",
	"AUTHELIA_SESSION_SECRET_FILE":                                "session",
	"AUTHELIA_STORAGE_ENCRYPTION_KEY_FILE":                        "storage",
	// Shared with Valkey, the session store (compose.yml).
	"AUTHELIA_SESSION_REDIS_PASSWORD_FILE": SessionStorePasswordFile,
}

// SessionStorePasswordFile is the password of Valkey, Authelia's session
// store, in Authelia's secrets folder.
const SessionStorePasswordFile = "redis"

// SMTPPasswordFile is the password of the Server e-mail in Authelia's secrets
// folder; empty without a Server e-mail.
const SMTPPasswordFile = "smtp"

// SMTPPasswordEnv returns the environment variable (KEY=value) for the SMTP
// password file mounted under mountDir. It is not part of Env: next to the
// filesystem notifier Authelia refuses it, even when the file is empty.
func SMTPPasswordEnv(mountDir string) string {
	return "AUTHELIA_NOTIFIER_SMTP_PASSWORD_FILE=" + mountDir + "/" + SMTPPasswordFile
}

// EnsureSecrets creates Authelia's secret files in dir when missing. Existing
// secrets are never rotated implicitly: changing the storage key would make
// Authelia's database unreadable.
func EnsureSecrets(dir string) error {
	for _, name := range secretFiles {
		p := filepath.Join(dir, name)
		if _, err := secrets.ReadSecretFile(p); err == nil {
			continue
		}
		if err := secrets.WriteSecretFile(p, []byte(secrets.HexToken(48)), true); err != nil {
			return err
		}
	}
	for _, name := range []string{SMTPPasswordFile, OIDCFile} {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := secrets.WriteSecretFile(p, nil, true); err != nil {
			return err
		}
	}
	return nil
}

// EnvArgs returns `docker run` -e arguments pointing Authelia at the secret
// files mounted under mountDir.
func EnvArgs(mountDir string) []string {
	var out []string
	for env, name := range secretFiles {
		out = append(out, "-e", env+"="+mountDir+"/"+name)
	}
	return out
}

// Env returns the environment variables (KEY=value) for the secret files
// mounted under mountDir.
func Env(mountDir string) []string {
	var out []string
	for env, name := range secretFiles {
		out = append(out, env+"="+mountDir+"/"+name)
	}
	return out
}
