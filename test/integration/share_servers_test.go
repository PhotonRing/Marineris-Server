//go:build integration

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// The servers of the Network shares run in containers, and the shares are mounted by
// the kernel of the computer that runs the tests: it needs the client, and a share
// has to be unmounted before its server stops, or processes can stay blocked.

// needsShareClient skips the test when this kernel cannot mount shares of this type
// ("nfs" or "cifs"). Asking for one makes it load the module, if it has it.
func needsShareClient(t *testing.T, kind string) {
	t.Helper()
	device, options := ":/x", "addr=127.0.0.1,nfsvers=4,soft"
	if kind == "cifs" {
		device, options = "//127.0.0.1/x", "username=x,password=x"
	}
	volume := "it-probe-" + kind
	docker(t, "volume", "create", "-o", "type="+kind, "-o", "o="+options, "-o", "device="+device, volume)
	defer docker(t, "volume", "rm", volume)
	out, err := exec.Command("docker", "run", "--rm", "-v", volume+":/x", "caddy:2.11-alpine", "true").CombinedOutput()
	if err == nil {
		t.Fatalf("a %s share was mounted without a server", kind)
	}
	if strings.Contains(string(out), "no such device") { // no such type of file system
		t.Skipf("NOT TESTED: the kernel of this computer has no %s client (module %s): %s", kind, kind, out)
	}
	t.Logf("the kernel has a %s client: %s", kind, out)
}

// sharesLeft names what the parts about Network shares could leave: a share that is
// mounted, its volume, its server.
func sharesLeft(t *testing.T) []string {
	t.Helper()
	var left []string
	mounts, err := os.ReadFile("/proc/mounts")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(mounts)) {
		if f := strings.Fields(line); len(f) > 2 && slices.Contains([]string{"nfs", "nfs4", "cifs"}, f[2]) {
			left = append(left, fmt.Sprintf("the mounted share %q", f[1]))
		}
	}
	if volumes := strings.Fields(docker(t, "volume", "ls", "-q")); len(volumes) > 0 {
		// One that went meanwhile is an error, and no part left it.
		out, _ := exec.Command("docker", append([]string{"volume", "inspect", "-f", "{{.Name}} {{.Options.type}}"}, volumes...)...).Output()
		for line := range strings.Lines(string(out)) {
			if name, kind, _ := strings.Cut(strings.TrimSpace(line), " "); slices.Contains([]string{"nfs", "nfs4", "cifs"}, kind) {
				left = append(left, fmt.Sprintf("the volume of a share %q", name))
			}
		}
	}
	for _, name := range strings.Fields(docker(t, "ps", "-a", "--format", "{{.Names}}")) {
		if name == "it-nfs-server" || name == "it-smb-server" {
			left = append(left, fmt.Sprintf("the server %q", name))
		}
	}
	return left
}

// shareServer is a container that serves folders to the whole computer.
type shareServer struct{ container, address string }

// startShareServer builds and starts a server of test/integration/<folder>, until
// the test is over. Clean up the stacks that mount its shares with t.Cleanup, after
// this: they go first.
func startShareServer(t *testing.T, folder, container string, port int, args ...string) shareServer {
	t.Helper()
	image := "marineris-it-" + folder + ":dev"
	docker(t, "build", "-q", "-t", image, folder)
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := exec.Command("docker", "logs", "--tail", "40", container).CombinedOutput()
			t.Logf("%s:\n%s", container, out)
		}
		docker(t, "rm", "-f", "-v", container)
	})
	docker(t, append(append([]string{"run", "-d", "--name", container}, args...), image)...)
	s := shareServer{container, strings.TrimSpace(docker(t, "inspect", "-f", "{{.NetworkSettings.Networks.bridge.IPAddress}}", container))}
	waitFor(t, container, time.Minute, func() error {
		out, err := exec.Command("docker", "exec", container, "grep", "-qi", fmt.Sprintf(":%04X [0:]* 0A ", port), "/proc/net/tcp", "/proc/net/tcp6").CombinedOutput()
		if err != nil {
			return fmt.Errorf("nothing listens on port %d: %w %s", port, err, out)
		}
		return nil
	})
	return s
}

// sh runs a script on the server, whose folders are the files of the shares.
func (s shareServer) sh(t *testing.T, script string) string {
	t.Helper()
	return strings.TrimSpace(docker(t, "exec", s.container, "sh", "-c", script))
}

// startNFSServer serves the folder /films, empty, with NFS 3 and 4.
func startNFSServer(t *testing.T) shareServer {
	t.Helper()
	// To open files by their handle.
	return startShareServer(t, "nfs", "it-nfs-server", 2049, "--cap-add", "SYS_ADMIN", "--cap-add", "DAC_READ_SEARCH")
}

// startSMBServer serves the folder /films, empty. Its users are those of addUser.
func startSMBServer(t *testing.T) shareServer {
	t.Helper()
	return startShareServer(t, "smb", "it-smb-server", 445)
}

// addUser gives the SMB server an account.
func (s shareServer) addUser(t *testing.T, name, password string) {
	t.Helper()
	cmd := exec.Command("docker", "exec", "-i", s.container, "sh", "-c", "useradd -M "+name+" && smbpasswd -s -a "+name)
	cmd.Stdin = strings.NewReader(password + "\n" + password + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("adding the user %s: %v %s", name, err, out)
	}
}
