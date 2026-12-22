package main

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/photonring/marineris-server/internal/config"
	"github.com/photonring/marineris-server/internal/crowdsec"
	"github.com/photonring/marineris-server/internal/store"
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

// marineris-init, which ends before CrowdSec's container starts, gives it the
// choice about sharing the database holds, and nothing while nobody has chosen.
func TestInitGivesTheChoiceAboutSharing(t *testing.T) {
	t.Setenv("MARINERIS_DATA_DIR", t.TempDir())
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	path := cfg.CrowdSecSharingPath()
	if err := initData(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a file before anyone has chosen: %v", err)
	}
	for _, share := range []bool{false, true} {
		st, err := store.Open(t.Context(), cfg.DBPath())
		if err != nil {
			t.Fatal(err)
		}
		_, err = st.UpdateSettings(t.Context(), func(s *store.Settings) error { s.CrowdSecSharing = &share; return nil })
		st.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := initData(); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != strconv.FormatBool(share)+"\n" {
			t.Errorf("%v: %q %v", share, b, err)
		}
	}
	raw, err := os.ReadFile("../../deploy/compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	command := string(raw)
	read, start := strings.Index(command, crowdsec.Folder+"/"+filepath.Base(path)+" "), strings.Index(command, "exec /bin/bash /docker_start.sh")
	if read < 0 || start < read {
		t.Errorf("compose.yml reads the choice at %d and starts CrowdSec at %d", read, start)
	}
	if !strings.Contains(command, "container_name: "+crowdsec.Container+"\n") {
		t.Errorf("no container named %s in compose.yml", crowdsec.Container)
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
