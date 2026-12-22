package stacks

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// What Compose really creates for use_api_socket: the socket under the path
// the policy judges, and no registry credentials, even if the user running
// Marineris has some.
func TestUseAPISocketMountsTheSocketWithoutCredentials(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DOCKER_CONFIG", filepath.Join(home, ".docker"))
	if err := os.MkdirAll(filepath.Join(home, ".docker"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".docker", "config.json"), []byte(`{"auths":{"registry.example":{"auth":"dXNlcjpwYXNz"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var created []string
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Api-Version", "1.51")
		w.Header().Set("Content-Type", "application/json")
		switch path := r.URL.Path; {
		case strings.HasSuffix(path, "/containers/create"):
			mu.Lock()
			created = append(created, string(body))
			mu.Unlock()
			w.WriteHeader(http.StatusInternalServerError) // the rest does not matter
			_, _ = io.WriteString(w, `{"message":"seen"}`)
		case strings.HasSuffix(path, "/containers/json"), strings.HasSuffix(path, "/networks"):
			_, _ = io.WriteString(w, `[]`)
		case strings.Contains(path, "/networks/") && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"no such network"}`)
		case strings.HasSuffix(path, "/networks/create"):
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"Id":"n"}`)
		case strings.Contains(path, "/images/"):
			_, _ = io.WriteString(w, `{"Id":"sha256:1","Os":"linux","Architecture":"amd64","Config":{}}`)
		default:
			_, _ = io.WriteString(w, `{"ApiVersion":"1.51","MinAPIVersion":"1.24","OSType":"linux","Os":"linux"}`)
		}
	}))
	t.Cleanup(engine.Close)

	root := filepath.Join(t.TempDir(), "stacks")
	m := NewManager(root, "tcp://"+strings.TrimPrefix(engine.URL, "http://"), []string{dockerSocketPath}, nil, installation(t, "marineris", "marineris-apps"), "marineris-apps")
	accepted := []Acceptance{{Setting: Setting{"a", "use_api_socket", "true"}}}
	err := m.Deploy(context.Background(), "s", []byte("services: {a: {image: x, use_api_socket: true}}"), nil, accepted)
	if len(created) != 1 {
		t.Fatalf("%d containers created (%v)", len(created), err)
	}
	var got struct {
		Env        []string
		HostConfig struct {
			Binds  []string
			Mounts []struct{ Source, Target string }
		}
	}
	if err := json.Unmarshal([]byte(created[0]), &got); err != nil {
		t.Fatal(err)
	}
	mounted := append([]string{}, got.HostConfig.Binds...)
	for _, mt := range got.HostConfig.Mounts {
		mounted = append(mounted, mt.Source+":"+mt.Target)
	}
	if len(mounted) != 1 || !strings.HasPrefix(mounted[0], dockerSocketPath+":"+dockerSocketPath) {
		t.Errorf("mounted %q", mounted)
	}
	if strings.Contains(created[0], "DOCKER_CONFIG") || strings.Contains(created[0], "/run/secrets") {
		t.Errorf("credentials handed over: %s", created[0])
	}
}
