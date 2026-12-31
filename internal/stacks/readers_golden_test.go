package stacks

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/golden"
)

// Entries under "volumes" of a service, then under "tmpfs".
var (
	readVolumes = []string{
		"data:/data", "data:/data:ro", "data:/data:rw", `"data:/data" # quoted`, "'data:/data'", "/cache", ".:/app", "./data:/data",
		"/srv/media:/media:ro", "/srv/${U:-me}:/data", "/mnt:/mnt:rslave", "/mnt:/mnt:ro,rslave", "/mnt:/mnt:rw,rslave", "/mnt:/mnt:rslave,ro",
		"data:/data:z", "/srv/a:/a:ro,z", "data:/data:nocopy", "/mnt:/mnt:slave", "/mnt:/mnt:rshared", "/mnt:/mnt:rslave,z", "data:/data:rslave",
		"data:/data:${MODE}", "${DATA:-/srv}:/data", "$DATA:/data", "data-${ENV}:/data", "data:${TARGET}", "~/films:/films", "a:/data", "/a:/b:/c:/d", "data:data",
		"[a, b]", "{type: volume, source: data, target: /data}", "{type: volume, target: /data}", "{type: volume, target: /data, read_only: true}",
		"{type: volume, source: data, target: /d, volume: {subpath: films/new}}", "{type: volume, source: data, target: /d, volume: {subpath: ../a}}",
		"{type: volume, source: data, target: /d, volume: {subpath: a, nocopy: true}}", "{type: volume, source: data, target: /d, volume: {nocopy: true}}",
		"{type: volume, target: /d, volume: {subpath: a}}", "{type: volume, source: data, target: /d, volume: {}}",
		"{type: bind, source: ./d, target: /data, read_only: true}", "{type: bind, source: ./d, target: /data, read_only: false}",
		"{type: bind, source: ./d, target: /data, read_only: '${RO}'}", "{type: bind, source: '${DATA:-/srv}', target: /data}",
		"{type: bind, source: /mnt, target: /mnt, bind: {propagation: rslave}}", "{type: bind, source: /mnt, target: /mnt, bind: {propagation: rshared}}",
		"{type: bind, source: /mnt, target: /mnt, bind: {create_host_path: true}}", "{type: volume, source: data, target: /data, x-note: hi}",
		"{type: image, source: alpine, target: /a}", "{source: data, target: /data}",
		"{type: tmpfs, target: /run}", "{type: tmpfs, target: /run, tmpfs: {}}", "{type: tmpfs, target: /run, tmpfs: {size: 64m}}",
		"{type: tmpfs, target: /run, tmpfs: {size: 64MB}}", "{type: tmpfs, target: /run, tmpfs: {size: 64 mib}}", "{type: tmpfs, target: /run, tmpfs: {size: 67108864}}",
		"{type: tmpfs, target: /run, tmpfs: {size: 1.5g, mode: 0700}}", "{type: tmpfs, target: /run, tmpfs: {size: 1g, mode: 01777}}",
		"{type: tmpfs, target: /run, tmpfs: {size: 1g, mode: 0o700}}", "{type: tmpfs, target: /run, tmpfs: {size: 1g, mode: 0}}",
		"{type: tmpfs, target: /run, tmpfs: {size: 0}}", "{type: tmpfs, target: /run, tmpfs: {mode: 0700}}", "{type: tmpfs, target: /run, tmpfs: {size: 100k}}",
		"{type: tmpfs, target: /run, tmpfs: {size: '${SIZE}'}}", "{type: tmpfs, target: /run, tmpfs: {size: 1e9}}", "{type: tmpfs, target: /run, tmpfs: {size: 64m, mode: 0900}}",
		"{type: tmpfs, target: /run, tmpfs: {size: 64m, mode: 010000}}", "{type: tmpfs, target: /run, tmpfs: {size: 64m, uid: 1}}",
		"{type: tmpfs, target: /run, tmpfs: {size: 64m}, read_only: true}", "{type: tmpfs, target: /run, tmpfs: {size: 64m}, read_only: false}",
		"{type: tmpfs, target: /run, tmpfs: {size: 64m}, source: x}",
	}
	readMemory = []string{
		"/run", "/run:size=64m # sockets", "/run:size=64M", "/run:size=67108864", "/run:mode=1777,size=2g", "/run:mode=700", "/run:size=0", "/run:mode=0",
		"/run:mode=0o700,size=64m", "/run:size=50%", "/run:size=064m", "/run:size=64mb", "/run:size=100k", "/run:size=${SIZE}", "/run:${OPTIONS}",
		"/run:size=64m,size=32m", "/run:size=64m,noexec", "/run:uid=1000", "/run:size=64m,", "/run:size=64m,ro", "run:size=64m", "/run/${USER:-me}:size=64m",
	}
	readNFSOptions = [][2]string{
		{"addr=nas.example.com,nfsvers=4.1,soft", ":/volume1/films"}, {"addr=192.168.1.10,vers=3,nolock,ro", "nas:/music"}, {"nosuid,nodev,addr=10.0.0.2", ":/f"},
		{"addr=fd00::2,nfsvers=4", "[fd00::2]:/f"}, {"addr=${NAS:-nas},nfsvers=4", ":/${SHARE}/f"}, {"addr=10.0.0.2,lock,vers=3", ":/f"}, {"addr=n,nolock,vers=4", ":/f"},
		{"nfsvers=4", "10.0.0.2:/f"}, {"addr=n", "/f"}, {"addr=n", ":f"}, {"addr=n,vers=2", ":/f"}, {"addr=n,vers=4,nfsvers=3", ":/f"}, {"addr=n,vers=4,minorversion=1", ":/f"},
		{"addr=n,ro,rw", ":/f"}, {"addr=n,addr=m", ":/f"}, {"addr=n, soft", ":/f"}, {"addr=n,dev", ":/f"}, {"addr=n,${MORE}", ":/f"}, {"addr=n,timeo=${T:-5,ro}", ":/f"},
		{"addr=${NAS:-a,ro}", ":/f"}, {"addr=n,password=hunter22", ":/f"}, {"addr=n,rslave", ":/f"}, {"addr=n", ":/a,b"}, {"addr=n,vers=", ":/f"}, {"addr=n,bind", ":/f"},
		{"addr=${NAS:-a/b}", ":/f"},
	}
	readSMBOptions = [][2]string{
		{"username=media,password=${FILMS_PASSWORD},uid=1000,gid=100,ro,nosuid,nodev", "//nas/films"}, {"username=u,password=hunter22", "//nas/films/series"},
		{"username=u,password=${GONE},uid=1,gid=1", "//nas/films"}, {"guest", "//nas/films"}, {"user=u,pass=a,,b,,,,c,vers=1.0", "//nas/films"},
		{"username=u,uid=${PUID}", "//${NAS}/media$$"}, {"addr=nas,username=u,password=p", "//nas/films"}, {"addr=n,username=u", "//nas/films"},
		{"addr=fd00::2,username=u", "//[fd00::2]/films"}, {"username=u", "nas/films"}, {"username=u", "//nas"}, {"username=u", "//nas:445/x"}, {"username=u", "//nas/100%"},
		{"username=u,user=v", "//nas/films"}, {"username=u,password=a,tail", "//nas/films"}, {"username=u,uid=media", "//nas/films"}, {"username=u,suid", "//nas/films"},
		{"username=u,password2=x", "//nas/films"}, {"username=u,credentials=/etc/x", "//nas/films"}, {"username=", "//nas/films"}, {"unc=//other/films", "//nas/films"},
		{"username=u,password=p,rw", "//nas/films"}, {"username=u,password=a,,b,nosuid,nodev,uid=1", "//nas/films"}, {"username=u,password=a,ro,b", "//nas/films"},
		{"username=u,password=a,,ro,uid=1", "//nas/films"}, {"username=u,password=a,,ro", "//nas/films"},
	}
)

// The demo reads a file by itself (web/src/demo): web/src/demo/readers.test.js compares
// it with what is recorded here.
func TestGoldenReaders(t *testing.T) {
	type recorded struct {
		Compose string        `json:"compose"`
		Env     string        `json:"env,omitempty"`
		Mounts  []Mount       `json:"mounts,omitempty"`
		Shares  []ShareView   `json:"shares,omitempty"`
		Volume  *ShareAddress `json:"volume,omitempty"` // as Docker has it
	}
	const env = "FILMS_PASSWORD='it is $5'\nNAS=nas.example.com\nSHARE=films\n"
	var all []recorded
	mounts := func(key, entry string) {
		compose := "services:\n  a:\n    image: x\n    " + key + ":\n      - " + entry + "\n"
		all = append(all, recorded{Compose: compose, Mounts: mountsOf(t, compose)})
	}
	for _, entry := range readVolumes {
		mounts("volumes", entry)
	}
	for _, entry := range readMemory {
		mounts("tmpfs", entry)
	}
	share := func(kind string, options [2]string) {
		compose := "services:\n  a:\n    image: x\n    volumes:\n      - films:/s\nvolumes:\n  films:\n    driver_opts:\n      type: " + kind + "\n      o: \"" + options[0] + "\"\n      device: \"" + options[1] + "\"\n"
		shares, err := Shares([]byte(compose), []byte(env))
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, recorded{Compose: compose, Env: env, Shares: shares,
			Volume: ShareIn(docker.Volume{Driver: "local", Options: DeclaredOptions([]byte(compose), []byte(env))[1]})})
	}
	for _, options := range readNFSOptions {
		share("nfs", options)
		share("nfs4", options)
	}
	for _, options := range readSMBOptions {
		share("cifs", options)
	}

	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(all); err != nil {
		t.Fatal(err)
	}
	golden.Compare(t, "testdata/readers.golden.json", out.Bytes())
}
