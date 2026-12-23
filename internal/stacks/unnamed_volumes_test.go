package stacks

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const (
	cacheVolume = "1111111111111111111111111111111111111111111111111111111111111111"
	imageVolume = "2222222222222222222222222222222222222222222222222222222222222222"
	otherVolume = "3333333333333333333333333333333333333333333333333333333333333333"
)

// earlierFile labels a container made from another version of the file.
var earlierFile = map[string]string{
	"com.docker.compose.project": "s", "com.docker.compose.service": "app", "com.docker.compose.oneoff": "False",
	"com.docker.compose.container-number": "1", "com.docker.compose.config-hash": "of the previous file",
}

// createdContainers runs a change of the stack "s" against a Docker engine
// where its service "app" has a container with these labels and mounts, and an
// image with these volumes. It returns the containers Compose asks for.
func createdContainers(t *testing.T, labels map[string]string, mounts []map[string]any, imageVolumes []string, change func(*Manager) error) []string {
	t.Helper()
	declared := map[string]any{}
	for _, v := range imageVolumes {
		declared[v] = struct{}{}
	}
	old := map[string]any{
		"Id": "0123456789abcdef", "Names": []string{"/s-app-1"}, "Image": "x", "ImageID": "sha256:1", "State": "running",
		"Labels": labels,
		"Mounts": mounts,
	}
	var mu sync.Mutex
	var created []string
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Api-Version", "1.51")
		w.Header().Set("Content-Type", "application/json")
		answer := func(status int, v any) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(v)
		}
		switch path := r.URL.Path; {
		case strings.HasSuffix(path, "/containers/create"):
			mu.Lock()
			created = append(created, string(body))
			mu.Unlock()
			answer(http.StatusInternalServerError, map[string]string{"message": "seen"}) // the rest does not matter
		case strings.HasSuffix(path, "/containers/json"):
			answer(http.StatusOK, []any{old})
		case strings.HasSuffix(path, "/networks"):
			answer(http.StatusOK, []any{})
		case strings.HasSuffix(path, "/networks/create"):
			answer(http.StatusCreated, map[string]string{"Id": "n"})
		case strings.Contains(path, "/networks/"):
			answer(http.StatusNotFound, map[string]string{"message": "no such network"})
		case strings.HasSuffix(path, "/images/create"):
			answer(http.StatusOK, map[string]string{"status": "up to date"})
		case strings.Contains(path, "/images/"):
			answer(http.StatusOK, map[string]any{"Id": "sha256:1", "Os": "linux", "Architecture": "amd64", "Config": map[string]any{"Volumes": declared}})
		case strings.Contains(path, "/volumes/"):
			answer(http.StatusOK, map[string]any{"Name": filepath.Base(path), "Driver": "local", "Labels": map[string]string{
				"com.docker.compose.project": "s", "com.docker.compose.volume": strings.TrimPrefix(filepath.Base(path), "s_"),
			}})
		default:
			answer(http.StatusOK, map[string]string{"ApiVersion": "1.51", "MinAPIVersion": "1.24", "OSType": "linux", "Os": "linux"})
		}
	}))
	t.Cleanup(engine.Close)

	m := NewManager(filepath.Join(t.TempDir(), "stacks"), "tcp://"+strings.TrimPrefix(engine.URL, "http://"), nil, nil, installation(t, "marineris", "marineris-apps"), "marineris-apps")
	err := change(m)
	mu.Lock()
	defer mu.Unlock()
	if len(created) == 0 && err != nil {
		t.Fatal(err)
	}
	return created
}

// recreatedMounts returns what the new container mounts, source by target, when
// the change replaces one made from an earlier file.
func recreatedMounts(t *testing.T, mounts []map[string]any, imageVolumes []string, change func(*Manager) error) map[string]string {
	t.Helper()
	created := createdContainers(t, earlierFile, mounts, imageVolumes, change)
	if len(created) != 1 {
		t.Fatalf("%d containers created", len(created))
	}
	var got struct {
		HostConfig struct {
			Binds  []string
			Mounts []struct{ Source, Target string }
		}
	}
	if err := json.Unmarshal([]byte(created[0]), &got); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, b := range got.HostConfig.Binds {
		source, rest, _ := strings.Cut(b, ":")
		target, _, _ := strings.Cut(rest, ":")
		out[target] = source
	}
	for _, mt := range got.HostConfig.Mounts {
		out[mt.Target] = mt.Source
	}
	return out
}

func volumeAt(target, name string) map[string]any {
	return map[string]any{"Type": "volume", "Name": name, "Source": "/var/lib/docker/volumes/" + name + "/_data", "Destination": target, "RW": true}
}

// changesOf are the changes that replace the container of a deployed stack.
func changesOf(compose string) map[string]func(*Manager) error {
	recreate := func(services ...string) func(*Manager) error {
		return func(m *Manager) error {
			return m.Recreate(context.Background(), "s", []byte(compose), nil, nil, services)
		}
	}
	return map[string]func(*Manager) error{
		"apply changes":        func(m *Manager) error { return m.Deploy(context.Background(), "s", []byte(compose), nil, nil) },
		"recreate the service": recreate("app"),
		"recreate the stack":   recreate(),
		"update the service": func(m *Manager) error {
			return m.ReplaceContainers(context.Background(), Definition{Name: "s", Compose: []byte(compose)}, []string{"app"})
		},
	}
}

func TestVolumesWithoutANameAreKept(t *testing.T) {
	compose := "services: {app: {image: x, volumes: ['/cache', 'data:/data']}}\nvolumes: {data: {}}\n"
	for name, change := range changesOf(compose) {
		t.Run(name, func(t *testing.T) {
			got := recreatedMounts(t, []map[string]any{
				volumeAt("/cache", cacheVolume), volumeAt("/from-image", imageVolume), volumeAt("/data", "s_data"),
			}, []string{"/from-image"}, change)
			for target, want := range map[string]string{"/cache": cacheVolume, "/from-image": imageVolume, "/data": "s_data"} {
				if got[target] != want {
					t.Errorf("%s: mounts %q, want %q", target, got[target], want)
				}
			}
		})
	}
}

// "Apply changes" leaves alone a container that already is what the file says.
func TestApplyingTheSameFileKeepsTheContainer(t *testing.T) {
	apply := changesOf("services: {app: {image: x, volumes: ['/cache', 'data:/data']}}\nvolumes: {data: {}}\n")["apply changes"]
	mounts := []map[string]any{volumeAt("/cache", cacheVolume), volumeAt("/data", "s_data")}
	first := createdContainers(t, earlierFile, mounts, nil, apply)
	if len(first) != 1 {
		t.Fatalf("another file: %d containers created", len(first))
	}
	var made struct{ Labels map[string]string }
	if err := json.Unmarshal([]byte(first[0]), &made); err != nil {
		t.Fatal(err)
	}
	if again := createdContainers(t, made.Labels, mounts, nil, apply); len(again) != 0 {
		t.Errorf("the same file: %d containers created", len(again))
	}
}

// The policy judges the file: what the previous container mounted by a name or
// from the host, and the file no longer has, does not come back.
func TestOnlyVolumesWithoutANameAreTakenFromThePreviousContainer(t *testing.T) {
	compose := "services: {app: {image: x, volumes: ['/folder', '/named', {type: tmpfs, target: /memory}], tmpfs: ['/scratch:size=1m']}}\n"
	folder := func(target string) map[string]any {
		return map[string]any{"Type": "bind", "Source": "/etc", "Destination": target, "RW": true}
	}
	for name, change := range changesOf(compose) {
		t.Run(name, func(t *testing.T) {
			got := recreatedMounts(t, []map[string]any{
				folder("/folder"), folder("/image-folder"), volumeAt("/named", "s_old"), volumeAt("/image-named", "s_older"),
				volumeAt("/memory", cacheVolume), volumeAt("/scratch", imageVolume), volumeAt("/gone", otherVolume),
			}, []string{"/image-folder", "/image-named", "/scratch"}, change)
			for target, source := range got {
				if source != "" {
					t.Errorf("%s: still mounts %q", target, source)
				}
			}
		})
	}
}
