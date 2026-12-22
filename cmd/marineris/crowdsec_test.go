package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/config"
)

// CrowdSec's secrets are generated once, for CrowdSec's container to read
// through the group, and never replaced.
func TestTheSecretsSharedWithCrowdSecAreGeneratedOnce(t *testing.T) {
	cfg, err := config.LoadFrom(func(k string) string {
		return map[string]string{"MARINERIS_DATA_DIR": t.TempDir()}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	read := func() []string {
		t.Helper()
		if err := prepare(cfg); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, path := range []string{cfg.BouncerKeyPath(), cfg.CrowdSecPasswordPath()} {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if st, _ := os.Stat(path); st.Mode().Perm() != 0o640 || len(b) != 64 {
				t.Errorf("%s: mode %o, %d characters", path, st.Mode().Perm(), len(b))
			}
			out = append(out, string(b))
		}
		return out
	}
	first := read()
	if first[0] == first[1] {
		t.Error("the two secrets are the same")
	}
	if again := read(); !slices.Equal(first, again) {
		t.Error("a second start replaced a secret")
	}
	if err := os.Chmod(cfg.CrowdSecPasswordPath(), 0o644); err != nil { //nolint:gosec // the mode refused below
		t.Fatal(err)
	}
	if err := prepare(cfg); err == nil {
		t.Error("a password everyone can read is accepted")
	}
}

// CrowdSec's container reads one folder of Marineris's, through the group, and
// compose.yml mounts that one, read-only.
func TestTheFolderSharedWithCrowdSec(t *testing.T) {
	cfg, err := config.LoadFrom(func(k string) string {
		return map[string]string{"MARINERIS_DATA_DIR": t.TempDir()}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := prepare(cfg); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(cfg.CrowdSecDir()); err != nil || !st.IsDir() || st.Mode().Perm() != 0o750 {
		t.Errorf("the folder: %v %v", st, err)
	}
	raw, err := os.ReadFile("../../deploy/compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(cfg.DataDir, cfg.TrustedAddressesPath())
	if err != nil {
		t.Fatal(err)
	}
	folder, file := filepath.Split(rel)
	for _, part := range []string{"- ${MARINERIS_DATA}/" + filepath.Clean(folder) + ":/run/marineris:ro\n", "/run/marineris/" + file + " "} {
		if !strings.Contains(string(raw), part) {
			t.Errorf("compose.yml misses %q", part)
		}
	}
}

// The listeners' refusal rests on names that compose.yml gives Marineris on
// one network each, and tells it through its environment.
func TestComposeNamesTheNetworksMarinerisTellsApart(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Services struct {
			Marineris struct {
				Environment map[string]string `yaml:"environment"`
				Networks    map[string]struct {
					Aliases []string `yaml:"aliases"`
				} `yaml:"networks"`
			} `yaml:"marineris"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	m := doc.Services.Marineris
	want := map[string]string{"ui": m.Environment["MARINERIS_EDGE_HOST"], "crowdsec": m.Environment["MARINERIS_CROWDSEC_SIDE"]}
	for network, n := range m.Networks {
		if name := want[network]; strings.Join(n.Aliases, " ") != name {
			t.Errorf("network %s: aliases %v, the environment says %q", network, n.Aliases, name)
		}
		delete(want, network)
	}
	if len(want) != 0 || m.Environment["MARINERIS_EDGE_HOST"] == "" || m.Environment["MARINERIS_CROWDSEC_SIDE"] == "" {
		t.Errorf("not found in compose.yml: %v", want)
	}
	if strings.Contains(string(raw), "gw_priority:") {
		t.Error("gw_priority: the oldest Compose the installation guide allows refuses the file")
	}
}
