//go:build linux

package configmgr

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/photonring/marineris-server/internal/store"
)

// autheliaWatcher reproduces how Authelia 4.39 hot-reloads its users file
// (internal/service/file_watcher.go and FileUserProvider.Reload): it watches
// the file's directory, reloads on a Create or Write event for the file, and
// skips any event within half a second of the last reload, for good: a
// skipped change is only seen at the next event. Events come from the kernel
// (inotify), as for fsnotify.
type autheliaWatcher struct {
	mu      sync.Mutex
	loaded  []byte
	skipped int
	fd      int
	stop    chan struct{}
	done    chan struct{}
}

func watchLikeAuthelia(t *testing.T, path string) *autheliaWatcher {
	t.Helper()
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		t.Fatal(err)
	}
	// fsnotify's Create is IN_CREATE|IN_MOVED_TO, its Write is IN_MODIFY.
	if _, err := unix.InotifyAddWatch(fd, filepath.Dir(path), unix.IN_CREATE|unix.IN_MOVED_TO|unix.IN_MODIFY); err != nil {
		t.Fatal(err)
	}
	w := &autheliaWatcher{fd: fd, stop: make(chan struct{}), done: make(chan struct{})}
	w.loaded, _ = os.ReadFile(path) //nolint:gosec // test file
	var cooldown time.Time
	go func() {
		defer close(w.done)
		buf := make([]byte, 64*1024)
		for {
			select {
			case <-w.stop:
				return
			default:
			}
			// Wake up as soon as an event arrives, as fsnotify's reader does.
			if _, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 50); err != nil && err != unix.EINTR { //nolint:gosec // small fd
				return
			}
			n, err := unix.Read(fd, buf)
			if err == unix.EAGAIN {
				continue
			}
			if err != nil || n <= 0 {
				return
			}
			for off := 0; off+unix.SizeofInotifyEvent <= n; {
				ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off])) //nolint:gosec // kernel-provided record
				name := string(bytes.TrimRight(buf[off+unix.SizeofInotifyEvent:off+unix.SizeofInotifyEvent+int(ev.Len)], "\x00"))
				off += unix.SizeofInotifyEvent + int(ev.Len)
				if name != filepath.Base(path) {
					continue
				}
				now := time.Now()
				w.mu.Lock()
				if now.Before(cooldown) {
					w.skipped++
				} else if data, err := os.ReadFile(path); err == nil && len(data) > 0 { //nolint:gosec // test file
					w.loaded = data
					cooldown = now.Add(time.Second / 2)
				}
				w.mu.Unlock()
			}
		}
	}()
	t.Cleanup(func() {
		close(w.stop)
		<-w.done
		_ = unix.Close(fd)
	})
	return w
}

// Changes to the users made one right after the other (a User re-enabled,
// then a Reset link for them) must all reach Authelia: the last one decides
// whether an old password still works.
func TestAutheliaSeesEveryUsersChange(t *testing.T) {
	t.Parallel()
	m, st, _, _ := setup(t)
	m.UsersGap = autheliaUsersGap // what this test is about
	ctx := context.Background()
	if err := m.EnsureAutheliaFiles(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyAuthelia(ctx, "admin", "first"); err != nil {
		t.Fatal(err)
	}
	usersFile := filepath.Join(m.cfg.AutheliaDir(), autheliaUsersFile)
	w := watchLikeAuthelia(t, usersFile)

	alice := &store.User{Username: "alice", PasswordHash: testHash, WebAuthnID: []byte("a")}
	if err := st.CreateUser(ctx, alice); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyAuthelia(ctx, "admin", "alice invited"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserDisabled(ctx, alice.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyAuthelia(ctx, "admin", "alice disabled"); err != nil {
		t.Fatal(err)
	}

	want, err := os.ReadFile(usersFile) //nolint:gosec // test file
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		w.mu.Lock()
		got, skipped := w.loaded, w.skipped
		w.mu.Unlock()
		if bytes.Equal(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Authelia kept a stale users file (%d change(s) skipped in its reload cooldown):\n%s\nwant:\n%s", skipped, got, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
