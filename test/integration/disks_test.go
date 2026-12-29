//go:build integration

package integration

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// otherDisksAreFollowed adds two disks as docs/monitoring.md says: a folder of
// /dev/shm, which is a filesystem of its own, and one that is not there, which
// Docker makes next to the data.
func otherDisksAreFollowed(t *testing.T, a *api) {
	const separate = "/dev/shm/marineris-it-disk"
	if err := os.Mkdir(separate, 0o755); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	// run.sh deletes the folder of the compose files.
	dir := os.Getenv("IT_COMPOSE_DIR")
	missing := filepath.Join(dir, "not-mounted")
	override := filepath.Join(dir, "compose.override.yml")
	lines := "services:\n  marineris:\n    volumes:\n      - " + separate + ":/host/disks/films:ro\n      - " + missing + ":/host/disks/backup:ro\n"
	if err := os.WriteFile(override, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	healthy := func() {
		t.Helper()
		waitFor(t, "marineris", 2*time.Minute, func() error {
			res, err := (&http.Client{Timeout: 5 * time.Second}).Get(localURL + "/api/health")
			if err != nil {
				return err
			}
			defer res.Body.Close()
			if res.StatusCode != 200 {
				return fmt.Errorf("health %d", res.StatusCode)
			}
			return nil
		})
	}
	t.Cleanup(func() {
		if err := os.Remove(override); err != nil {
			t.Error(err)
		}
		stackCompose(t, "up", "-d", "--no-deps", "marineris")
		healthy()
		_ = os.Remove(separate)
	})

	// Compose reads this file by itself, next to compose.yml.
	read := exec.Command("docker", "compose", "--env-file", os.Getenv("IT_ENV_FILE"), "config", "marineris")
	read.Dir = dir
	if out, err := read.CombinedOutput(); err != nil || !strings.Contains(string(out), "target: /host/disks/films") || !strings.Contains(string(out), "target: /host/net-dev") {
		t.Fatalf("Compose does not add compose.override.yml to compose.yml: %v\n%s", err, out)
	}
	stackCompose(t, "-f", override, "up", "-d", "--no-deps", "marineris")
	healthy()

	var fs syscall.Statfs_t
	if err := syscall.Statfs(separate, &fs); err != nil {
		t.Fatal(err)
	}
	size := float64(fs.Blocks) * float64(fs.Bsize)
	waitFor(t, "a measurement of the disks", time.Minute, func() error {
		disks := map[string]map[string]any{}
		var names []string
		for _, d := range a.must("GET", "/api/measurements/server?period=1h", nil)["disks"].([]any) {
			disk := d.(map[string]any)
			names = append(names, disk["name"].(string))
			disks[disk["name"].(string)] = disk
		}
		if got := strings.Join(names, " "); got != "Data backup films" {
			return fmt.Errorf("the disks are %q", got)
		}
		current := func(name string) any { return disks[name]["used"].(map[string]any)["current"] }
		if films := disks["films"]; films["with_data"] != false || films["total"] != size || current("films") == nil {
			return fmt.Errorf("the separate disk, of %.0f bytes: with_data %v, total %v, used %v", size, films["with_data"], films["total"], current("films"))
		}
		if backup := disks["backup"]; backup["with_data"] != true || backup["total"] != nil || current("backup") != nil {
			return fmt.Errorf("the disk that is not mounted: with_data %v, total %v, used %v", backup["with_data"], backup["total"], current("backup"))
		}
		if current("Data") == nil {
			return fmt.Errorf("the disk of the data is not measured")
		}
		return nil
	})
}
