package crowdsec

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/photonring/marineris-server/internal/secrets"
)

const (
	// Container is the name of CrowdSec's container (compose.yml).
	Container = "marineris-crowdsec"
	// Folder is where that container mounts the folder it shares with
	// Marineris (compose.yml).
	Folder = "/run/marineris"
)

// WriteSharing gives CrowdSec's container the choice of sharing the attacks it
// detects: it reads the file each time it starts, before CrowdSec does
// anything. A file that already says so is left as it is, date included.
func WriteSharing(path string, share bool) error {
	if now, _, err := ReadSharing(path); err == nil && now == share {
		return nil
	}
	if err := secrets.WriteFileAtomic(path, []byte(strconv.FormatBool(share)+"\n"), 0o640, false); err != nil {
		return err
	}
	// The date is compared with the container's start, and the one the kernel
	// gives can be some milliseconds late.
	now := time.Now()
	return os.Chtimes(path, now, now)
}

// ReadSharing returns the choice in the file and since when it is there.
// Without a file (os.ErrNotExist), CrowdSec keeps the setting it has.
func ReadSharing(path string) (share bool, since time.Time, err error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path from the process configuration
	if err != nil {
		return false, time.Time{}, err
	}
	st, err := os.Stat(path)
	if err != nil {
		return false, time.Time{}, err
	}
	switch strings.TrimSpace(string(raw)) {
	case "true":
		return true, st.ModTime(), nil
	case "false":
		return false, st.ModTime(), nil
	}
	return false, time.Time{}, fmt.Errorf("%s holds neither true nor false", path)
}
