package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/photonring/marineris-server/internal/auth"
	"github.com/photonring/marineris-server/internal/config"
	"github.com/photonring/marineris-server/internal/configmgr"
	"github.com/photonring/marineris-server/internal/crowdsec"
	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/email"
	"github.com/photonring/marineris-server/internal/measurements"
	"github.com/photonring/marineris-server/internal/secrets"
	"github.com/photonring/marineris-server/internal/setup"
	"github.com/photonring/marineris-server/internal/stacks"
	"github.com/photonring/marineris-server/internal/store"
	"github.com/photonring/marineris-server/internal/sysinfo"
	"github.com/photonring/marineris-server/internal/webhooks"
)

const (
	testUser     = "admin"
	testPassword = "Valles-Marineris-2026!"
	uiHost       = "marineris.example.com"
)

type fakeCaddy struct {
	mu   sync.Mutex
	fail error
	// refuses, when set, limits fail to the configurations containing it.
	refuses string
	loads   int
	running []byte
	// down is why it does not answer; hangs, until who asks gives up.
	down  error
	hangs bool
}

func (f *fakeCaddy) Load(_ context.Context, cfg []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loads++
	if f.fail != nil && strings.Contains(string(cfg), f.refuses) {
		return f.fail
	}
	f.running = cfg
	return nil
}
func (f *fakeCaddy) Healthy(ctx context.Context) error {
	f.mu.Lock()
	down, hangs := f.down, f.hangs
	f.mu.Unlock()
	if hangs {
		<-ctx.Done()
		return ctx.Err()
	}
	return down
}

// settledLoads waits for the server's background applies, then returns how
// many configurations were sent to Caddy.
func (e *env) settledLoads() int {
	e.srv.Wait()
	e.caddy.mu.Lock()
	defer e.caddy.mu.Unlock()
	return e.caddy.loads
}

type fakeDocker struct {
	mu      sync.Mutex
	actions []string
	// invalid, when set, is what `authelia validate-config` refuses every
	// candidate configuration with.
	invalid string
	// refuses limits invalid to the configurations containing all of it.
	refuses []string
	// onRun, when set, is called at the start of every validation.
	onRun func()
	// system are the containers of Marineris itself, when a test has them.
	system []docker.Container
	// valkey is Valkey's container, in the list when it has a name.
	valkey docker.Container
	// counters is what the containers use, and has more of them (runs, uses).
	counters fakeCounters
	// lastRun is the last helper container started.
	lastRun docker.RunSpec
	// listed counts the lists of containers asked for; listErr fails them.
	listed  atomic.Int64
	listErr error
	// listHangs: a list of containers never comes, until its context ends.
	listHangs atomic.Bool
	// Caddy's place on the apps network, the calls that changed it, and how
	// many of the next ones fail (-1: all).
	caddyAt    docker.AppsEndpoint
	network    []string
	failJoins  int
	failLeaves int
	// leftAnyway: a leave that fails has taken Caddy off all the same.
	leftAnyway bool
	// endpointErr fails the reads of Caddy's place.
	endpointErr error
	// autheliaCommand is what Authelia's container runs.
	autheliaCommand []string
	// inspectErr fails the inspection of a container.
	inspectErr error
	// onInspect, when set, is called at the start of every inspection, which fails
	// with its error.
	onInspect func(context.Context) error
	// crowdsec is CrowdSec's container; a restart changes when it started.
	crowdsec docker.Detail
	// actionErr fails the actions on containers.
	actionErr error
	// imagesFixed: the socket proxy of an older compose.yml, which lets no image
	// be changed. imagesErr is given instead of its answer.
	imagesFixed bool
	imagesErr   error
	imagesAsked int
	// networks are those Docker lists; networksErr fails the list.
	networks    []docker.Network
	networksErr error
	// volumes are those Docker lists.
	volumes []docker.Volume
	// engine has the images, and the containers made from them.
	engine *fakeEngine
	// events is what happens to the containers, as the test says.
	events *fakeEvents
	// logs is what the containers write.
	logs *fakeLogs
}

func (f *fakeDocker) AppsEndpoint(_ context.Context, ref string) (docker.AppsEndpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ref != "marineris-caddy" {
		return docker.AppsEndpoint{}, errors.New("not Caddy: " + ref)
	}
	if f.endpointErr != nil {
		return docker.AppsEndpoint{}, f.endpointErr
	}
	return f.caddyAt, nil
}

func (f *fakeDocker) LeaveApps(_ context.Context, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.network = append(f.network, "leave "+ref)
	if f.failLeaves != 0 {
		f.failLeaves--
		if f.leftAnyway {
			f.caddyAt = docker.AppsEndpoint{}
		}
		return errors.New("the daemon does not answer")
	}
	f.caddyAt = docker.AppsEndpoint{}
	return nil
}

func (f *fakeDocker) JoinApps(_ context.Context, ref string, at docker.AppsEndpoint) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.network = append(f.network, "join "+ref+" as "+strings.Join(at.Aliases, " "))
	if f.failJoins != 0 {
		f.failJoins--
		return errors.New("the daemon is busy")
	}
	at.Joined = true
	f.caddyAt = at
	return nil
}

// networkCalls returns the calls that moved Caddy on the apps network since
// the last time.
func (e *env) networkCalls() string {
	e.docker.mu.Lock()
	defer e.docker.mu.Unlock()
	calls := strings.Join(e.docker.network, "\n")
	e.docker.network = nil
	return calls
}

func (f *fakeDocker) Run(_ context.Context, spec docker.RunSpec) (int64, string, error) {
	f.mu.Lock()
	onRun := f.onRun
	f.mu.Unlock()
	if onRun != nil {
		onRun()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastRun = spec
	cfg := candidateConfig(spec)
	for _, part := range f.refuses {
		if !strings.Contains(cfg, part) {
			return 0, "", nil
		}
	}
	if f.invalid != "" {
		return 1, f.invalid, nil
	}
	return 0, "", nil
}

// newFakeDocker is a server started from this version's compose.yml.
func newFakeDocker() *fakeDocker {
	return &fakeDocker{
		engine: newFakeEngine(),
		// As Docker 29 lists them, and a network with IPv6.
		networks: []docker.Network{
			{ID: "n1", Name: "none", Driver: "null", Scope: "local"},
			{ID: "n2", Name: "bridge", Driver: "bridge", Scope: "local", Subnets: []netip.Prefix{netip.MustParsePrefix("172.17.0.0/16")}},
			{ID: "n3", Name: "marineris-apps", Driver: "bridge", Scope: "local", Stack: "marineris",
				Subnets: []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16"), netip.MustParsePrefix("fd42:4110:6713::/64")}},
		},
		events:          newFakeEvents(),
		logs:            newFakeLogs(),
		valkey:          docker.Container{ID: "vk", Name: "marineris-valkey", Stack: "marineris", Service: "valkey", State: "running", Health: "healthy", System: true, Ports: []int{}, Networks: []string{}},
		caddyAt:         docker.AppsEndpoint{Joined: true, Aliases: []string{"marineris-caddy", "caddy"}},
		autheliaCommand: []string{"/bin/sh", "-c", "X_AUTHELIA_CONFIG=/config/configuration.yml,/secrets/oidc.yml"},
		crowdsec: docker.Detail{Container: docker.Container{ID: "cs", Name: "marineris-crowdsec", State: "running"},
			Mounts: []string{"/data/crowdsec:/run/marineris (bind)"}, StartedAt: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)},
	}
}

// candidateConfig is the configuration.yml a validation is given.
func candidateConfig(spec docker.RunSpec) string {
	b, _ := os.ReadFile(filepath.Join(strings.TrimSuffix(spec.Binds[0], ":/config:ro"), "configuration.yml"))
	return string(b)
}

func (f *fakeDocker) Action(_ context.Context, ref, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, action+":"+ref)
	if f.actionErr != nil {
		return f.actionErr
	}
	if ref == f.crowdsec.Name && action != "stop" {
		f.crowdsec.State, f.crowdsec.StartedAt = "running", time.Now().UTC().Format(time.RFC3339Nano)
	}
	return f.engine.acts(ref, action)
}

func (f *fakeDocker) valkeys() []docker.Container {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.valkey.Name == "" {
		return nil
	}
	return []docker.Container{f.valkey}
}
func (f *fakeDocker) Ping(context.Context) error { return nil }
func (f *fakeDocker) List(ctx context.Context) ([]docker.Container, error) {
	f.listed.Add(1)
	if f.listHangs.Load() {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append(append([]docker.Container{
		{ID: "abc", Name: "web", State: "running", Ports: []int{80}, Networks: []string{}},
		{ID: "def", Name: "media-jellyfin-1", Stack: "media", Service: "jellyfin", State: "running", Health: "healthy", Ports: []int{8096}, Networks: []string{}},
		{ID: "ghi", Name: "media-helper-1", Stack: "media", Service: "helper", State: "exited", Ports: []int{}, Networks: []string{}},
		{ID: "jkl", Name: "tools-app-1", Stack: "tools", Service: "app", State: "running", Ports: []int{80}, Networks: []string{}},
	}, append(f.valkeys(), f.logs.containers(f.system)...)...), append(f.engine.list(), f.counters.list()...)...), nil
}
func (f *fakeDocker) Inspect(ctx context.Context, ref string) (*docker.Detail, error) {
	if f.onInspect != nil {
		if err := f.onInspect(ctx); err != nil {
			return nil, err
		}
	}
	if f.inspectErr != nil {
		return nil, f.inspectErr
	}
	if f.counters.holds(ref) {
		return nil, fmt.Errorf("the daemon does not answer: %w", context.DeadlineExceeded)
	}
	if d := f.counters.inspect(f.engine.list(), ref); d != nil {
		return d, nil
	}
	if d, own, err := f.engine.inspect(ref); own {
		return d, err
	}
	for _, c := range f.logs.containers(f.system) {
		if ref == c.Name || strings.HasPrefix(c.ID, ref) {
			return f.logs.inspected(c), nil
		}
	}
	if f.logs.had(f.system, ref) {
		return nil, errRemoved
	}
	if ref == f.crowdsec.Name {
		f.mu.Lock()
		defer f.mu.Unlock()
		d := f.crowdsec
		return &d, nil
	}
	d := &docker.Detail{Container: docker.Container{ID: "abc", Name: ref}}
	if ref == "marineris-authelia" {
		d.Command = f.autheliaCommand
	}
	return d, nil
}
func (f *fakeDocker) Remove(context.Context, string) error { return nil }
func (f *fakeDocker) ConnectToApps(_ context.Context, ref string) error {
	f.engine.attach(ref)
	return nil
}
func (f *fakeDocker) Networks(context.Context) ([]docker.Network, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.networksErr != nil {
		return nil, f.networksErr
	}
	return f.networks, nil
}
func (f *fakeDocker) Volumes(context.Context) ([]docker.Volume, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]docker.Volume{}, f.volumes...), nil
}
func (f *fakeDocker) RemoveVolume(context.Context, string) error { return nil }

// fakeStacks records what would reach Docker through Compose, and the folders
// removed.
type fakeStacks struct {
	mu    sync.Mutex
	calls []string
	// onCall, when set, is called at the start of every one of them.
	onCall func(call string)
	// kept are the volumes that stay when a stack is deleted with them.
	kept []stacks.KeptVolume
	// server is the Docker the names and policy are checked with.
	server stacks.Docker
	// locked is the source of the locked stacks the server gave.
	locked func(context.Context) ([]stacks.LockedStack, error)
	// stored is the source of all the stacks the server gave.
	stored func(context.Context) ([]stacks.StoredStack, error)
	// portalHosts is the source of the portal hosts the server gave.
	portalHosts func(context.Context) (map[string]bool, error)
	// imagesLeft is the source of the images not to download again.
	imagesLeft func(context.Context, string) (map[string]bool, error)
	// engine runs the stacks made of its images.
	engine *fakeEngine
	// shares is set for the tests of changed Network shares (withShares).
	shares *fakeShares
}

func (f *fakeStacks) record(call string) {
	if f.onCall != nil {
		f.onCall(call)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeStacks) manager() *stacks.Manager {
	host := "tcp://127.0.0.1:1" // never the Docker of this computer
	if f.shares != nil {
		host = f.shares.host
	}
	m := stacks.NewManager("/srv/marineris-test/stacks", host, []string{"/srv"}, []string{"marineris"}, f.server, "marineris-apps")
	m.SetLocked(f.locked)
	m.SetStored(f.stored)
	m.SetPortalHosts(f.portalHosts)
	return m
}
func (f *fakeStacks) SetPortalHosts(source func(context.Context) (map[string]bool, error)) {
	f.portalHosts = source
}
func (f *fakeStacks) SetLocked(source func(context.Context) ([]stacks.LockedStack, error)) {
	f.locked = source
}
func (f *fakeStacks) SetStored(source func(context.Context) ([]stacks.StoredStack, error)) {
	f.stored = source
}
func (f *fakeStacks) SetImagesLeft(source func(context.Context, string) (map[string]bool, error)) {
	f.imagesLeft = source
}

// toRun are the images of services of a stack, all of them without services, once
// what Compose downloads before it makes containers is there.
func (f *fakeStacks) toRun(ctx context.Context, name string, c, e []byte, services []string) ([]stacks.ServiceImage, error) {
	left, err := f.imagesLeft(ctx, name)
	if err != nil {
		return nil, err
	}
	images := sharedFirst(of(f.Images(ctx, name, c, e), services))
	f.engine.pull(images, left)
	return images, nil
}
func (f *fakeStacks) FormerVolumes(ctx context.Context, st stacks.StoredStack, deployed bool) (map[string]string, error) {
	return f.manager().FormerVolumes(ctx, st, deployed)
}
func (f *fakeStacks) LockedVolumes(ctx context.Context) ([]stacks.LockedVolume, error) {
	return f.manager().LockedVolumes(ctx)
}

// marinerisDocker is a server where only Marineris is installed.
type marinerisDocker struct{}

func (marinerisDocker) List(context.Context) ([]docker.Container, error) {
	return []docker.Container{{ID: "f00d", Name: "marineris", Stack: "marineris", System: true}}, nil
}
func (marinerisDocker) Networks(context.Context) ([]docker.Network, error) {
	return []docker.Network{{ID: "a1", Name: "marineris_ui", Stack: "marineris"}, {ID: "a2", Name: "marineris-apps", Stack: "marineris"}}, nil
}

func (marinerisDocker) Volumes(context.Context) ([]docker.Volume, error) {
	return []docker.Volume{{Name: "marineris_caddy-admin", Driver: "local", Stack: "marineris", System: true}}, nil
}

// Check runs the real loader and policy (no Docker involved).
func (f *fakeStacks) Check(ctx context.Context, name string, c, e []byte) ([]stacks.Violation, error) {
	return f.manager().Check(ctx, name, c, e)
}
func (f *fakeStacks) CheckName(ctx context.Context, name string) error {
	return f.manager().CheckName(ctx, name)
}
func (f *fakeStacks) DeclaredVolumes(ctx context.Context, name string, c, e []byte) ([]stacks.DeclaredVolume, error) {
	return f.manager().DeclaredVolumes(ctx, name, c, e)
}
func (f *fakeStacks) Survey(ctx context.Context, cs []docker.Container) *stacks.Survey {
	return f.manager().Survey(ctx, cs)
}
func (f *fakeStacks) Images(ctx context.Context, name string, c, e []byte) []stacks.ServiceImage {
	return f.manager().Images(ctx, name, c, e)
}
func (f *fakeStacks) WrittenInFile(ctx context.Context, name string, c []byte) []stacks.Setting {
	return f.manager().WrittenInFile(ctx, name, c)
}
func (f *fakeStacks) Deploy(ctx context.Context, name string, c, e []byte, accepted []stacks.Acceptance) error {
	if _, err := f.manager().Deployable(ctx, name, c, e, accepted); err != nil {
		return err
	}
	f.record("deploy:" + name)
	images, err := f.toRun(ctx, name, c, e, nil)
	if err != nil {
		return err
	}
	return f.engine.replace(name, images, false)
}
func (f *fakeStacks) Recreate(ctx context.Context, name string, c, e []byte, accepted []stacks.Acceptance, services []string) error {
	if _, err := f.manager().Deployable(ctx, name, c, e, accepted); err != nil {
		return err
	}
	f.record("recreate:" + name)
	images, err := f.toRun(ctx, name, c, e, services)
	if err != nil {
		return err
	}
	return f.engine.replace(name, images, true)
}
func (f *fakeStacks) Down(_ context.Context, name string, volumes bool) ([]stacks.KeptVolume, error) {
	f.record("down:" + name)
	if !volumes {
		return nil, nil
	}
	return f.kept, nil
}

// VolumesToRemove are those Docker files under the stack.
func (f *fakeStacks) VolumesToRemove(ctx context.Context, name string) ([]docker.Volume, error) {
	vols, err := f.server.Volumes(ctx)
	return slices.DeleteFunc(vols, func(v docker.Volume) bool { return v.Stack != name || v.System }), err
}
func (f *fakeStacks) Stop(_ context.Context, name string) error {
	f.record("stop stack:" + name)
	return nil
}
func (f *fakeStacks) PinVolumes(ctx context.Context, name string, c []byte, deployed bool) ([]byte, error) {
	return f.manager().PinVolumes(ctx, name, c, deployed)
}
func (f *fakeStacks) Move(_ context.Context, from, to string) error {
	f.record("move:" + from + ":" + to)
	return nil
}
func (f *fakeStacks) Remove(name string) error {
	f.record("remove:" + name)
	return nil
}
func (f *fakeStacks) BindRoots() []string { return []string{"/srv"} }

// serverLog keeps what the server logs: every Administrator can read it, as
// the log of its container.
type serverLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *serverLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *serverLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

type env struct {
	t        *testing.T
	srv      *Server
	store    *store.Store
	caddy    *fakeCaddy
	docker   *fakeDocker
	engine   *fakeEngine // of docker and stacks
	registry *fakeRegistry
	github   *fakeGitHub
	receiver *fakeReceiver
	stacks   *fakeStacks
	crowdsec *fakeCrowdSec
	// crowdsecClient is the server's real client of the fake CrowdSec.
	crowdsecClient *crowdsec.Client
	edge           *httptest.Server
	local          *httptest.Server
	setup          *setup.Service
	autheliaKeys   *fakeAutheliaPasskeys
	configs        *configmgr.Manager
	log            *serverLog
	answers        *answerLog
	// procDir stands for /proc in the measurements; empty until a test fills it.
	// Its file "host-net-dev" stands for the host's network counters, and its
	// folder "host-disks" for the one of the other disks.
	procDir string
	spaces  *fakeSpaces
	// lastRound is the time of the last round of measurement made by rounds.
	lastRound time.Time
}

// grace is how long a component is down before its Alert opens.
const grace = 2 * time.Minute

// rounds makes a round of measurement, which opens and closes the Alerts, then
// one more after each of these times.
func (e *env) rounds(after ...time.Duration) {
	e.t.Helper()
	if e.lastRound.IsZero() {
		e.lastRound = time.Now()
	}
	for _, d := range append([]time.Duration{10 * time.Second}, after...) {
		e.lastRound = e.lastRound.Add(d)
		e.srv.Measurements.Round(e.t.Context(), e.lastRound)
		e.srv.components.running.Wait()
		e.srv.sending.Wait()
	}
}

func init() { auth.CheapHashesForTests() }

// testMeter reads the server's figures in procDir, and the space of the disks in
// spaces.
func testMeter(procDir, dataDir string, spaces *fakeSpaces) *sysinfo.Meter {
	return &sysinfo.Meter{Proc: procDir, NetDev: filepath.Join(procDir, "host-net-dev"), DataDir: dataDir, DisksDir: filepath.Join(procDir, "host-disks"),
		Statfs: func(path string) (total, used uint64) {
			if path == dataDir {
				return spaces.of("")
			}
			return spaces.of(filepath.Base(path))
		}}
}

// fakeSpaces is how full the disks are, by name, "" for the one of the data:
// half full unless the test says otherwise.
type fakeSpaces struct {
	mu      sync.Mutex
	percent map[string]float64
}

// unreadable is a disk that gives no answer.
const unreadable = -1

func (f *fakeSpaces) of(disk string) (total, used uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	percent, ok := f.percent[disk]
	switch {
	case !ok:
		percent = 50
	case percent == unreadable:
		return 0, 0
	}
	return 1_000_000, uint64(percent * 10_000)
}

// emptyDatabase is a database file as store.Open leaves a new one. Each test
// server starts from a copy instead of running every migration again.
var emptyDatabase = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "marineris-empty-db-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "marineris.db")
	st, err := store.Open(context.Background(), path)
	if err != nil {
		return nil, err
	}
	// Closing it writes everything into the one file.
	if err := st.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWith(t, nil)
}

// testBox is the master key box of every test server.
func testBox() *secrets.Box {
	box, _ := secrets.NewBox(bytes.Repeat([]byte{4}, 32))
	return box
}

// newEnvWith starts a test server; seed, when set, first writes the database
// file the server then opens (an older schema, for upgrade tests).
func newEnvWith(t *testing.T, seed func(dbPath string)) *env {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	cfg, err := config.LoadFrom(func(k string) string {
		if k == "MARINERIS_DATA_DIR" {
			return dir
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if seed != nil {
		seed(cfg.DBPath())
	} else {
		empty, err := emptyDatabase()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfg.DBPath(), empty, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box := testBox()
	out := &serverLog{}
	log := slog.New(slog.NewTextHandler(out, nil))
	fc, fd, fap := &fakeCaddy{}, newFakeDocker(), &fakeAutheliaPasskeys{}
	fs := &fakeStacks{server: marinerisDocker{}, engine: fd.engine}
	freg := newFakeRegistry(t, fd.engine)
	fgh := newFakeGitHub(t)
	frc := newFakeReceiver(t)
	fcs := newFakeCrowdSec(t)
	reach := frc.outbound(fd)
	csc := crowdsec.New(fcs.URL, func() (string, error) { return "machine-password", nil })
	csc.BouncerKey = func() (string, error) { return "bouncer-key", nil }
	cm := configmgr.New(cfg, st, box, fc, fd, log)
	cm.HealthTimeout = time.Second
	cm.UsersGap = 0 // no real Authelia reads the file
	cm.JoinGap = 0
	cm.AutheliaHealth = func(context.Context) error { return nil }
	sv := setup.New(st, box, cfg.SetupTokenPath())
	procDir, spaces := t.TempDir(), &fakeSpaces{percent: map[string]float64{}}
	// Never started: the tests make the rounds.
	history := measurements.New(ctx, cfg.MeasurementsPath(), testMeter(procDir, cfg.DataDir, spaces), fd, log)
	t.Cleanup(func() { history.Close() })
	srv := New(Deps{
		Config: cfg, Store: st, Box: box, Setup: sv,
		Sessions:         auth.NewSessions(st, 30*time.Minute, 12*time.Hour),
		Passkeys:         auth.NewPasskeys(st, "Marineris"),
		AutheliaPasskeys: fap,
		Throttle:         auth.NewThrottle(),
		Email:            &email.Sender{},
		Configs:          cm, Docker: fd, Stacks: fs, CrowdSec: csc,
		Registry:    freg.client(),
		Releases:    fgh.client(),
		Webhooks:    webhooks.New(reach),
		Outbound:    reach,
		UpdateClock: fd.engine.clock,

		Measurements: history,
		Log:          log, Version: "test",
		UI: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>ui</html>")) }),
	})
	srv.liveTurn = 50 * time.Millisecond                                            // a test that looks at a live log sets its own
	srv.liveLogs.Limits.Views, srv.liveLogs.Limits.Wait = 1000, 50*time.Millisecond // those of live_logs_limits_test.go set the real ones
	e := &env{t: t, srv: srv, store: st, caddy: fc, docker: fd, engine: fd.engine, registry: freg, github: fgh, receiver: frc, stacks: fs, crowdsec: fcs, crowdsecClient: csc, setup: sv, autheliaKeys: fap, configs: cm, log: out, answers: &answerLog{}, procDir: procDir, spaces: spaces}
	// Runs before the TempDir cleanup (cleanups run last-in, first-out).
	t.Cleanup(srv.Wait)
	e.edge = httptest.NewServer(srv.Handler(Edge))
	e.local = httptest.NewServer(srv.Handler(Local))
	t.Cleanup(e.edge.Close)
	t.Cleanup(e.local.Close)
	return e
}

// client is a minimal browser: it keeps the session cookie (even though the
// test servers are plain HTTP), the CSRF token and sends a fixed Origin.
type client struct {
	t      *testing.T
	base   string
	origin string
	cookie string
	csrf   string
	header map[string]string
	// answers keeps what it is answered, for secrets_test.go.
	answers *answerLog
}

func (e *env) localClient() *client {
	return &client{t: e.t, base: e.local.URL, origin: e.local.URL, header: map[string]string{}, answers: e.answers}
}

func (e *env) edgeClient() *client {
	return &client{t: e.t, base: e.edge.URL, origin: "https://" + uiHost, header: map[string]string{}, answers: e.answers}
}

type resp struct {
	Status int
	Body   map[string]any
	Raw    []byte
	Header http.Header
}

// request is one that carries what a browser sends by itself.
func (c *client) request(method, path string, rd io.Reader) *http.Request {
	req, _ := http.NewRequest(method, c.base+path, rd)
	if c.origin != "" {
		req.Header.Set("Origin", c.origin)
	}
	if c.cookie != "" {
		req.Header.Set("Cookie", auth.SessionCookie+"="+c.cookie)
	}
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range c.header {
		req.Header.Set(k, v)
	}
	return req
}

func (c *client) do(method, path string, body any) resp {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			rd = strings.NewReader(b)
		case []byte:
			rd = bytes.NewReader(b)
		default:
			j, _ := json.Marshal(b)
			rd = bytes.NewReader(j)
		}
	}
	req := c.request(method, path, rd)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	c.answers.keep(method+" "+path, res.StatusCode, raw)
	for _, ck := range res.Cookies() {
		if ck.Name == auth.SessionCookie {
			if ck.MaxAge < 0 {
				c.cookie = ""
			} else {
				c.cookie = ck.Value
			}
		}
	}
	out := resp{Status: res.StatusCode, Raw: raw, Header: res.Header}
	_ = json.Unmarshal(raw, &out.Body)
	if tok, ok := out.Body["csrf_token"].(string); ok {
		c.csrf = tok
	}
	return out
}

// mustDo makes a request that must succeed, and returns its answer.
func mustDo(t *testing.T, c *client, method, path string, body any) resp {
	t.Helper()
	r := c.do(method, path, body)
	if r.Status != 200 {
		t.Fatalf("%s %s: %d %s", method, path, r.Status, r.Raw)
	}
	return r
}

// setPortalSubdomain moves the sign-in portal of every domain.
func setPortalSubdomain(t *testing.T, owner *client, subdomain string) {
	t.Helper()
	st := mustDo(t, owner, "GET", "/api/settings", nil).Body
	delete(st, "setup_complete")
	st["auth_subdomain"] = subdomain
	mustDo(t, owner, "PUT", "/api/settings", st)
}

// array decodes a JSON array response.
func (r resp) array() []map[string]any {
	var out []map[string]any
	_ = json.Unmarshal(r.Raw, &out)
	return out
}

func (r resp) code() string {
	s, _ := r.Body["code"].(string)
	return s
}

// completeSetup runs first-run setup through the local listener and returns
// a logged-in local client and the TOTP secret.
func (e *env) completeSetup() (*client, string) {
	e.t.Helper()
	tok, err := e.setup.EnsureToken(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	c := e.localClient()
	r := c.do("POST", "/api/setup/begin", map[string]string{"setup_token": tok, "username": testUser})
	if r.Status != 200 {
		e.t.Fatalf("setup begin: %d %s", r.Status, r.Raw)
	}
	secret := r.Body["totp_secret"].(string)
	code, _ := auth.TOTPCode(secret, auth.TOTPStep(time.Now()))
	r = c.do("POST", "/api/setup/finish", map[string]string{
		"setup_token": tok, "username": testUser, "password": testPassword,
		"totp_code": code, "acme_email": "ops@example.com", "ui_host": uiHost,
	})
	if r.Status != 200 {
		e.t.Fatalf("setup finish: %d %s", r.Status, r.Raw)
	}
	// It goes on restarting Authelia, which a test would take for its own doing.
	e.srv.Wait()
	// The edge clients here talk to Marineris directly, not through Caddy and
	// Authelia: test Marineris's own sign-in (sso_test.go tests Authelia's).
	e.setAutheliaProtection(false)
	return c, secret
}

func (e *env) setAutheliaProtection(on bool) {
	e.t.Helper()
	if _, err := e.store.UpdateSettings(context.Background(), func(s *store.Settings) error {
		s.UIProtectWithAuthelia = on
		return nil
	}); err != nil {
		e.t.Fatal(err)
	}
}

// login performs password + TOTP login. It waits for the next TOTP step when
// needed so codes are never reused (replay protection).
func (e *env) login(c *client, secret string) resp {
	e.t.Helper()
	r := c.do("POST", "/api/auth/login", map[string]string{"username": testUser, "password": testPassword})
	if r.Status != 200 {
		return r
	}
	return c.do("POST", "/api/auth/login/mfa", map[string]string{"mfa_token": r.Body["mfa_token"].(string), "code": e.freshCode(secret)})
}

func (e *env) freshCode(secret string) string {
	e.t.Helper()
	return e.unusedCode(testUser, secret)
}

// openDB is a second connection to the server's database.
func (e *env) openDB() *sql.DB {
	e.t.Helper()
	db, err := sql.Open("sqlite", "file:"+e.srv.Config.DBPath()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { db.Close() })
	return db
}

// lastApplied is the id of the applied version of a component.
func (e *env) lastApplied(component string) int64 {
	e.t.Helper()
	v, err := e.store.LastAppliedConfig(context.Background(), component)
	if err != nil {
		e.t.Fatalf("no applied %s version: %v", component, err)
	}
	return v.ID
}

// forgetInputs makes a version look like one made before 0.2.3.
func (e *env) forgetInputs(id int64) {
	e.t.Helper()
	if _, err := e.openDB().Exec("UPDATE config_history SET inputs = '', overridden = 0 WHERE id = ?", id); err != nil {
		e.t.Fatal(err)
	}
}

// unusedCode returns a TOTP code that user's replay protection accepts.
func (e *env) unusedCode(user, secret string) string {
	e.t.Helper()
	ctx := context.Background()
	u, err := e.store.GetUserByName(ctx, user)
	if err != nil {
		e.t.Fatal(err)
	}
	step := auth.TOTPStep(time.Now())
	if step <= u.TOTPLastStep {
		// Pretend the last code was used long ago, so tests do not have
		// to wait 30 s for the next window.
		if _, err := e.openDB().ExecContext(ctx, "UPDATE users SET totp_last_step = ? WHERE id = ?", step-2, u.ID); err != nil {
			e.t.Fatal(err)
		}
	}
	code, _ := auth.TOTPCode(secret, step)
	return code
}

func totpNow(secret string) (string, error) {
	return auth.TOTPCode(secret, auth.TOTPStep(time.Now()))
}

// caddyRefuses makes Caddy answer err to every configuration containing part
// ("" for all of them); nil ends it.
func (e *env) caddyRefuses(part string, err error) {
	e.caddy.mu.Lock()
	defer e.caddy.mu.Unlock()
	e.caddy.refuses, e.caddy.fail = part, err
}

// autheliaRefuses makes authelia validate-config report problem for every
// configuration containing all the parts; "" ends it.
func (e *env) autheliaRefuses(problem string, parts ...string) {
	e.docker.mu.Lock()
	defer e.docker.mu.Unlock()
	e.docker.refuses, e.docker.invalid = parts, problem
	if problem != "" {
		e.docker.invalid = "2026-12-21T10:00:00Z  - " + problem
	}
}

// appliedEnv is usersEnv with Authelia's configuration applied once.
func appliedEnv(t *testing.T) (*env, *client) {
	t.Helper()
	e := usersEnv(t)
	owner := e.signedIn(testUser)
	if r := owner.do("POST", "/api/config/apply", nil); r.Status != 200 {
		t.Fatalf("first apply: %d %s", r.Status, r.Raw)
	}
	return e, owner
}

// audited lists the audit entries whose action starts with prefix, newest
// first. The format takes the actor, action, target, success and details.
func (e *env) audited(prefix, format string) []string {
	e.t.Helper()
	entries, err := e.store.ListAudit(context.Background(), 200)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, a := range entries {
		if strings.HasPrefix(a.Action, prefix) {
			out = append(out, fmt.Sprintf(format, a.Actor, a.Action, a.Target, a.Success, a.Details))
		}
	}
	return out
}
