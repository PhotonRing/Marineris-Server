//go:build integration

package integration

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// logsAreDownloaded downloads a log larger than the memory of Marineris, through Caddy,
// Authelia and the socket proxy: whole, by slow browsers, and by some whose
// User signs out at the portal. Part of TestStack.
func logsAreDownloaded(t *testing.T, a *api, secret string) {
	const host, big = "home." + zone, "it-log-big"
	const lines = 3_000_000 // about 690 MB
	// How many may be downloaded at once: change it with livelogs.DefaultLimits to
	// measure something else.
	const slow = 3
	remove := func() { docker(t, "rm", "-f", "-v", big) }
	remove() // of a run that was killed
	t.Cleanup(remove)
	docker(t, "run", "--name", big, "-d", "--log-driver", "json-file", "busybox:1.37.0", "awk",
		fmt.Sprintf(`BEGIN { t = sprintf("%%200s", ""); gsub(" ", "x", t); for (i = 1; i <= %d; i++) print "\033[32mline\033[0m", i, t }`, lines))
	waitFor(t, "a big log", 5*time.Minute, func() error {
		if out := strings.TrimSpace(docker(t, "inspect", "--format", "{{.State.Status}}", big)); out != "exited" {
			return fmt.Errorf("the container is %s", out)
		}
		return nil
	})

	freshStepUp(t, a, secret)
	changeSettings(t, a, map[string]any{"ui_host": host, "ui_protect_with_authelia": true})
	defer changeSettings(t, a, map[string]any{"ui_host": ""})
	c := edgeClient()
	c.Timeout = 10 * time.Minute
	c.Jar, _ = cookiejar.New(nil)
	ask := func(path string) (*http.Response, error) { return c.Get("https://" + host + path) }
	signInAtPortal(t, c, secret, "https://"+host+"/containers", func() error {
		res, err := ask("/api/containers")
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("HTTP %d", res.StatusCode)
		}
		return nil
	})

	// The highest memory of both since the last call, in MiB.
	limits := map[string]float64{"marineris": 512, "marineris-socket-proxy": 64}
	var highest sync.Map
	var over atomic.Bool
	var measuring sync.WaitGroup
	measuring.Go(func() {
		for !over.Load() {
			for name := range limits {
				out := docker(t, "stats", "--no-stream", "--format", "{{.MemUsage}}", name)
				used, _, _ := strings.Cut(out, "MiB")
				mib, err := strconv.ParseFloat(used, 64)
				if err != nil {
					t.Errorf("%s: %s", name, out)
					return
				}
				if was, seen := highest.Load(name); !seen || was.(float64) < mib {
					highest.Store(name, mib)
				}
			}
		}
	})
	defer func() { over.Store(true); measuring.Wait() }()
	took := func(what string) {
		t.Helper()
		for name, limit := range limits {
			mib, _ := highest.LoadAndDelete(name)
			t.Logf("%s: %s takes %.0f MiB of %.0f", what, name, mib, limit)
			if m, ok := mib.(float64); !ok || m > limit*3/4 {
				t.Errorf("%s: %s takes %v MiB of %.0f", what, name, mib, limit)
			}
		}
	}

	path := "/api/containers/" + big + "/logs/download"
	open := func() io.ReadCloser {
		t.Helper()
		res, err := ask(path)
		if err != nil {
			t.Fatal(err)
		}
		if kind := res.Header.Get("Content-Disposition"); res.StatusCode != http.StatusOK || !strings.Contains(kind, "filename="+big+"_") {
			t.Fatalf("HTTP %d, %q", res.StatusCode, kind)
		}
		return res.Body
	}
	// reads checks that every line is there, in order, up to the end of the file. pace is
	// called after each line.
	x := strings.Repeat("x", 200)
	reads := func(body io.Reader, pace func(line int)) (size int, err error) {
		in := bufio.NewReaderSize(body, 1<<20)
		for i := 1; i <= lines; i++ {
			line, err := in.ReadString('\n')
			if err != nil {
				return size, fmt.Errorf("line %d: %w", i, err)
			}
			at, text, _ := strings.Cut(line, " ")
			if text != fmt.Sprintf("line %d %s\n", i, x) || !strings.HasSuffix(at, "Z") {
				return size, fmt.Errorf("line %d is %.80q", i, line)
			}
			size += len(line)
			pace(i)
		}
		if _, err := in.ReadByte(); err != io.EOF {
			return size, fmt.Errorf("after the last line: %v", err)
		}
		return size, nil
	}

	began := time.Now()
	body := open()
	size, err := reads(body, func(int) {})
	body.Close()
	if err != nil || size>>20 < 512 {
		t.Fatalf("%d MB: %v", size>>20, err)
	}
	t.Logf("%d MB in %v", size>>20, time.Since(began).Round(time.Second))
	took("one download")

	// Browsers that read 100 MB, then 1 MB a second: what they do not take yet fills
	// the buffers on the way. Caddy cuts one that takes nothing for a minute.
	type browser struct {
		hurry chan struct{} // closed: it reads as fast as it can again
		over  chan error
	}
	var browsers []browser
	var started sync.WaitGroup
	for range slow {
		body := open()
		defer body.Close()
		b := browser{make(chan struct{}), make(chan error, 1)}
		browsers = append(browsers, b)
		started.Add(1)
		go func() {
			var once sync.Once
			defer once.Do(started.Done)
			_, err := reads(body, func(line int) {
				if line < 450_000 || line%450 != 0 {
					return
				}
				once.Do(started.Done)
				select {
				case <-b.hurry:
				case <-time.After(100 * time.Millisecond):
				}
			})
			b.over <- err
		}()
	}
	started.Wait()
	res, err := ask(path + "?check=1")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(raw), "already being downloaded") {
		t.Errorf("one more: HTTP %d %s", res.StatusCode, raw)
	}
	time.Sleep(70 * time.Second) // the rights are checked meanwhile
	took(fmt.Sprintf("%d slow browsers", slow))
	close(browsers[0].hurry)
	if err := <-browsers[0].over; err != nil {
		t.Errorf("a slow browser that hurries at the end: %v", err)
	}

	// Signed out at the portal, not in Marineris: a download still ends.
	req, _ := http.NewRequest("POST", "https://auth."+zone+"/api/logout", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if res, err = c.Do(req); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("signing out: HTTP %d", res.StatusCode)
	}
	time.Sleep(65 * time.Second)
	for _, b := range browsers[1:] {
		close(b.hurry)
		err := <-b.over
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("signed out, a download ends with: %v", err)
		}
		t.Logf("signed out: %v", err)
	}
	for name := range limits {
		if out := docker(t, "inspect", "--format", "{{.State.OOMKilled}} {{.RestartCount}}", name); strings.TrimSpace(out) != "false 0" {
			t.Errorf("%s: killed or restarted: %s", name, out)
		}
	}
}
