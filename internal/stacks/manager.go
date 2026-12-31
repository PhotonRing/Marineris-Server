package stacks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/cli/cli/command"
	"github.com/docker/cli/cli/flags"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/docker/compose/v5/pkg/compose"
	"github.com/moby/moby/client"

	"github.com/photonring/marineris-server/internal/docker"
	"github.com/photonring/marineris-server/internal/secrets"
	"github.com/photonring/marineris-server/internal/validate"
)

// MaxComposeSize bounds compose and .env documents.
const MaxComposeSize = 256 << 10

// PolicyError reports the findings that prevent a deployment.
type PolicyError struct{ Violations []Violation }

// State tells whether the Owner can accept what blocks the stack
// (StateWaiting) or nobody can (StateRefused).
func (e *PolicyError) State() State { return NewReview(e.Violations, nil).Policy }

// Error names the settings only: it goes to the audit log, and values and
// messages can quote the stack's .env.
func (e *PolicyError) Error() string {
	names := make([]string, 0, len(e.Violations))
	for _, v := range e.Violations {
		switch {
		case v.Setting == "":
			names = append(names, "invalid compose file")
		case v.Service == "":
			names = append(names, v.Setting)
		default:
			names = append(names, v.Service+": "+v.Setting)
		}
	}
	why := "refused by the policy: "
	if e.State() == StateWaiting {
		why = "waits for the Owner: "
	}
	return why + strings.Join(names, "; ")
}

// Docker lists what already exists on the server (docker.Client).
type Docker interface {
	List(ctx context.Context) ([]docker.Container, error)
	Networks(ctx context.Context) ([]docker.Network, error)
	Volumes(ctx context.Context) ([]docker.Volume, error)
}

// Manager loads, checks and deploys stacks.
type Manager struct {
	root          string
	dockerHost    string
	bindRoots     []string
	reservedNames []string
	docker        Docker
	appsNetwork   string

	mu      sync.Mutex
	service api.Compose
	// engine is the Docker client Compose was given.
	engine client.APIClient
	// ownProjects are the Compose projects of Marineris last seen.
	ownProjects map[string]bool

	// locked is the source of the locked stacks (SetLocked).
	locked func(context.Context) ([]LockedStack, error)
	// stored is the source of all the stacks (SetStored).
	stored func(context.Context) ([]StoredStack, error)
	// imagesLeft is the source of the images a stack left (SetImagesLeft).
	imagesLeft func(context.Context, string) (map[string]bool, error)
	// portalHosts is the source of the portal hosts (SetPortalHosts).
	portalHosts func(context.Context) (map[string]bool, error)
}

// NewManager returns a manager storing stacks under root (which must have
// the same absolute path on the host and in the Marineris container). The
// folder that holds root is Marineris's data folder: apart from the stacks,
// everything in it is Marineris's own.
// appsNetwork is the only network of Marineris that stacks may join.
func NewManager(root, dockerHost string, bindRoots, reservedNames []string, dk Docker, appsNetwork string) *Manager {
	return &Manager{root: root, dockerHost: dockerHost, bindRoots: bindRoots, reservedNames: reservedNames, docker: dk, appsNetwork: appsNetwork}
}

// BindRoots returns the host directories bind mounts may come from (besides
// the stack's own directory). The Docker socket is not one.
func (m *Manager) BindRoots() []string {
	return slices.DeleteFunc(slices.Clone(m.bindRoots), func(root string) bool { return root == dockerSocket })
}

// Dir returns the directory of a stack.
func (m *Manager) Dir(name string) string { return filepath.Join(m.root, name) }

func (m *Manager) policy(name string) Policy {
	return Policy{StacksDir: m.root, StackDir: m.Dir(name), AllowedBindRoots: m.bindRoots, ReservedNames: m.reservedNames, AppsNetwork: m.appsNetwork}
}

// existing lists what the server has, telling what is Marineris's own. Its
// networks and volumes are those created by the compose project of its
// containers, whatever that project is called and whichever of them run. What
// its containers are attached to would be the wrong list: the Owner may have
// connected Caddy to an application's network.
func (m *Manager) existing(ctx context.Context) (Server, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cs, err := m.docker.List(ctx)
	if err != nil {
		return Server{}, err
	}
	return m.existingAround(ctx, cs)
}

// existingAround is existing for the containers Docker already listed.
func (m *Manager) existingAround(ctx context.Context, cs []docker.Container) (Server, error) {
	nets, err := m.docker.Networks(ctx)
	if err != nil {
		return Server{}, err
	}
	vols, err := m.docker.Volumes(ctx)
	if err != nil {
		return Server{}, err
	}
	projects := m.projectsOf(cs)
	s := Server{OwnProjects: projects}
	for _, c := range cs {
		s.Containers = append(s.Containers, Existing{ID: c.ID, Name: c.Name, Own: c.System})
		if c.System {
			s.OwnPaths = append(s.OwnPaths, m.hostFiles(c)...)
		}
	}
	for _, n := range nets {
		s.Networks = append(s.Networks, Existing{ID: n.ID, Name: n.Name, Own: projects[n.Stack] && n.Name != m.appsNetwork})
	}
	for _, v := range vols {
		own := projects[v.Stack] || v.System
		s.Volumes = append(s.Volumes, Volume{Name: v.Name, Own: own, Driver: v.Driver, Options: v.Options})
		if own {
			// Docker's folder may be inside an allowed root, and so may the
			// folder of a volume the Owner has moved to another disk.
			s.OwnPaths = append(s.OwnPaths, v.Mountpoint)
			if isBound(v.Options) {
				s.OwnPaths = append(s.OwnPaths, v.Options["device"])
			}
		}
	}
	slices.Sort(s.OwnPaths)
	s.OwnPaths = slices.Compact(s.OwnPaths) // its containers share most of them
	if s.LockedVolumes, err = m.lockedVolumes(ctx, vols); err != nil {
		return s, err
	}
	if s.VolumeOwners, err = m.volumeOwners(ctx, vols); err != nil {
		return s, err
	}
	s.PortalHosts, err = m.currentPortalHosts(ctx)
	return s, err
}

// hostFiles returns what one of Marineris's containers has on the host: the data
// folder, what else it mounts, and the folder and files of its Compose project,
// whose .env says what the server allows.
func (m *Manager) hostFiles(c docker.Container) []string {
	out := hostPaths(c.Mounts, filepath.Dir(m.root))
	folders := []string{c.ProjectDir}
	for _, mt := range c.Mounts {
		folders = append(folders, mt.Source)
	}
	for _, folder := range folders {
		if folder != "" && !m.isShared(folder) {
			out = append(out, folder)
		}
	}
	if c.ProjectDir != "" {
		out = append(out, filepath.Join(c.ProjectDir, ".env"))
	}
	for _, f := range c.ProjectFiles {
		if !filepath.IsAbs(f) {
			f = filepath.Join(c.ProjectDir, f)
		}
		out = append(out, f)
	}
	return out
}

// isShared tells whether a folder is an allowed root, or holds one: were all of
// it Marineris's, stacks could no longer use what the server allows them.
func (m *Manager) isShared(folder string) bool {
	return filepath.Clean(folder) == "/" || slices.ContainsFunc(m.BindRoots(), func(root string) bool {
		return filepath.Clean(root) != filepath.Clean(m.root) && within(root, folder)
	})
}

// hostPaths returns where on the host a folder seen by a container is,
// according to its mounts.
func hostPaths(mounts []docker.Mount, folder string) []string {
	var out []string
	for _, mt := range mounts {
		if rel, err := filepath.Rel(mt.Destination, folder); err == nil && within(folder, mt.Destination) {
			out = append(out, filepath.Join(mt.Source, rel))
		}
	}
	return out
}

// Load parses a compose document for stack name and checks it against the
// policy. Docker is only asked for the existing containers, networks and volumes.
// Interpolation only sees the stack's own .env content: never the
// environment of the Marineris process.
func (m *Manager) Load(ctx context.Context, name string, composeYAML, env []byte) (*types.Project, []Violation, error) {
	project, vs, err := m.parse(ctx, name, composeYAML, env)
	if project == nil {
		return nil, vs, err
	}
	pol := m.policy(name)
	var derr error
	if pol.Server, derr = m.existing(ctx); derr != nil {
		// Refuse rather than deploy unchecked; the stack can still be saved.
		return project, append(Check(project, pol), Violation{Setting: "networks", Level: Refused, Partial: true, Message: "Docker does not answer: the networks and volumes of this stack could not be checked"}), nil //nolint:nilerr // reported as a violation
	}
	return project, Check(project, pol), nil
}

// parse loads a compose document. Without a project, the findings or the error
// say why.
func (m *Manager) parse(ctx context.Context, name string, composeYAML, env []byte) (*types.Project, []Violation, error) {
	if err := validate.StackName(name); err != nil {
		return nil, nil, fmt.Errorf("stack name %w", err)
	}
	if len(composeYAML) > MaxComposeSize || len(env) > MaxComposeSize {
		return nil, nil, errors.New("compose file or .env too large")
	}
	if vs := PreScan(composeYAML); len(vs) > 0 {
		for i := range vs {
			vs[i].Partial = true
		}
		return nil, vs, nil
	}
	envMap, err := parseEnv(env)
	if err != nil {
		return nil, nil, err
	}
	dir := m.Dir(name)
	cd := types.ConfigDetails{
		WorkingDir:  dir,
		ConfigFiles: []types.ConfigFile{{Filename: filepath.Join(dir, "compose.yaml"), Content: composeYAML}},
		Environment: envMap,
	}
	project, lerr := loadFromDetails(ctx, cd, name)
	if lerr != nil {
		// An invalid document is a finding for the user, not a server error.
		why := MaskText(lerr.Error(), DeclaredOptions(composeYAML, env)...)
		return nil, []Violation{{Message: why, Level: Refused, Partial: true}}, nil //nolint:nilerr // reported as a violation
	}
	for svcName, s := range project.Services {
		s.CustomLabels = map[string]string{
			api.ProjectLabel:     project.Name,
			api.ServiceLabel:     svcName,
			api.VersionLabel:     api.ComposeVersion,
			api.WorkingDirLabel:  project.WorkingDir,
			api.ConfigFilesLabel: filepath.Join(dir, "compose.yaml"),
			api.OneoffLabel:      "False",
		}
		project.Services[svcName] = s
	}
	return project, nil, nil
}

// Write stores the compose file and .env of a stack on disk (the .env with
// mode 0600), so that relative bind mounts and env files resolve.
func (m *Manager) Write(name string, composeYAML, env []byte) error {
	if err := validate.StackName(name); err != nil {
		return err
	}
	dir := m.Dir(name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	if err := secrets.WriteFileAtomic(filepath.Join(dir, "compose.yaml"), composeYAML, 0o640, false); err != nil {
		return err
	}
	return secrets.WriteFileAtomic(filepath.Join(dir, ".env"), env, 0o600, false)
}

// lastDeployed returns the files of a stack that Write stored last. The error is
// fs.ErrNotExist when there is no compose.yaml. A .env that is there but cannot be
// read is an error too: without its variables, the file could name other volumes
// than those the stack uses, and what is deleted is decided from them.
func (m *Manager) lastDeployed(name string) (composeYAML, env []byte, err error) {
	if composeYAML, err = os.ReadFile(filepath.Join(m.Dir(name), "compose.yaml")); err != nil {
		return nil, nil, err
	}
	env, err = os.ReadFile(filepath.Join(m.Dir(name), ".env"))
	if errors.Is(err, fs.ErrNotExist) {
		return composeYAML, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return composeYAML, env, nil
}

func (m *Manager) compose() (api.Compose, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.service != nil {
		return m.service, nil
	}
	// The docker CLI library reads its config from DOCKER_CONFIG; point it
	// at an empty private directory so no host credentials are involved.
	cfgDir, err := os.MkdirTemp("", "marineris-docker-")
	if err != nil {
		return nil, err
	}
	_ = os.Setenv("DOCKER_CONFIG", cfgDir)
	dockerCli, err := command.NewDockerCli(command.WithCombinedStreams(&bytes.Buffer{}))
	if err != nil {
		return nil, err
	}
	if err := dockerCli.Initialize(&flags.ClientOptions{Hosts: []string{m.dockerHost}}); err != nil {
		return nil, err
	}
	svc, err := compose.NewComposeService(keepingCli{dockerCli})
	if err != nil {
		return nil, err
	}
	m.service, m.engine = svc, dockerCli.Client()
	return svc, nil
}

// Deployable loads a stack and returns it only if it may be deployed: its name
// is free, nothing in it is refused, and the Owner accepted what is unsafe.
// What is deployed is the project returned, not the files read again.
func (m *Manager) Deployable(ctx context.Context, name string, composeYAML, env []byte, accepted []Acceptance) (*types.Project, error) {
	if err := m.CheckName(ctx, name); err != nil {
		return nil, err
	}
	project, vs, err := m.Load(ctx, name, composeYAML, env)
	if err != nil {
		return nil, err
	}
	if err := NewReview(vs, accepted).Err(); err != nil {
		return nil, err
	}
	return project, nil
}

// Deploy checks (Deployable) and starts, or updates, a stack.
func (m *Manager) Deploy(ctx context.Context, name string, composeYAML, env []byte, accepted []Acceptance) error {
	project, err := m.Deployable(ctx, name, composeYAML, env, accepted)
	if err != nil {
		return err
	}
	if err := m.Write(name, composeYAML, env); err != nil {
		return err
	}
	svc, err := m.compose()
	if err != nil {
		return err
	}
	if err := m.keepImagesLeft(ctx, project); err != nil {
		return err
	}
	return m.up(ctx, svc, project, deployOptions())
}

func deployOptions() api.CreateOptions {
	return api.CreateOptions{
		RemoveOrphans:        true,
		Recreate:             api.RecreateDiverged,
		RecreateDependencies: api.RecreateDiverged,
	}
}

// Recreate recreates services of a deployed stack (every service when none
// is given) from its current definition. Other services are left as they are.
func (m *Manager) Recreate(ctx context.Context, name string, composeYAML, env []byte, accepted []Acceptance, services []string) error {
	project, err := m.Deployable(ctx, name, composeYAML, env, accepted)
	if err != nil {
		return err
	}
	for _, s := range services {
		if _, ok := project.Services[s]; !ok {
			return fmt.Errorf("stack %s has no service %q", name, s)
		}
	}
	if err := m.Write(name, composeYAML, env); err != nil {
		return err
	}
	svc, err := m.compose()
	if err != nil {
		return err
	}
	if len(services) > 0 {
		// Compose converges the whole project it is given: narrow it to the
		// services and their dependencies.
		if project, err = project.WithSelectedServices(services); err != nil {
			return err
		}
	}
	if err := m.keepImagesLeft(ctx, project); err != nil {
		return err
	}
	return m.up(ctx, svc, project, recreateOptions(services))
}

func recreateOptions(services []string) api.CreateOptions {
	return api.CreateOptions{
		Services:             services,
		Recreate:             api.RecreateForce,
		RecreateDependencies: api.RecreateDiverged,
	}
}

// Down stops and removes a stack's containers and networks. Volumes are kept
// unless removeVolumes is set, those without a name and those of its former
// names included; it then returns those that stay all the same, because
// something else uses them. Compose is not asked to remove any: it only knows
// under which name Docker files a volume, not who uses it.
func (m *Manager) Down(ctx context.Context, name string, removeVolumes bool) ([]KeptVolume, error) {
	if err := validate.StackName(name); err != nil {
		return nil, err
	}
	if err := m.CheckName(ctx, name); err != nil {
		return nil, err
	}
	svc, err := m.compose()
	if err != nil {
		return nil, err
	}
	var remove []string
	var kept []KeptVolume
	if removeVolumes {
		if remove, kept, err = m.volumesToRemove(ctx, name); err != nil {
			return nil, err
		}
	}
	if err := svc.Down(ctx, name, api.DownOptions{RemoveOrphans: true}); err != nil {
		return nil, err
	}
	return kept, m.removeVolumes(ctx, remove)
}

// Remove deletes the stack directory from disk.
func (m *Manager) Remove(name string) error {
	if err := validate.StackName(name); err != nil {
		return err
	}
	return os.RemoveAll(m.Dir(name))
}

// loadFromDetails loads a project from memory. Remote resources and
// include/extends files are disabled (PreScan also refuses them).
func loadFromDetails(ctx context.Context, cd types.ConfigDetails, name string) (*types.Project, error) {
	return loader.LoadWithContext(ctx, cd, func(o *loader.Options) {
		// A file is loaded each time its stack is shown or listed: a variable
		// that .env does not set is not worth a line in the log every time.
		o.Interpolate.Substitute = func(s string, mapping template.Mapping) (string, error) {
			return template.SubstituteWithOptions(s, mapping, template.WithoutLogging)
		}
		o.SetProjectName(name, true)
		o.ResolvePaths = true
		o.SkipInclude = true
		o.ResourceLoaders = nil
		o.Profiles = []string{"*"}
	})
}

func parseEnv(env []byte) (map[string]string, error) {
	out := map[string]string{}
	for i, line := range strings.Split(string(env), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		k = strings.TrimSpace(strings.TrimPrefix(k, "export "))
		if !ok || k == "" || strings.ContainsAny(k, " \t\"'$") {
			return nil, fmt.Errorf(".env line %d: expected KEY=value", i+1)
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		out[k] = v
	}
	return out, nil
}

// ServiceImage is the image of a service.
type ServiceImage struct {
	Service string `json:"service"`
	Image   string `json:"image"`
	// PullPolicy is what the file says of downloading it, "" when nothing.
	PullPolicy string `json:"-"`
	// Task: another service waits for it to end (service_completed_successfully).
	Task bool `json:"-"`
	// ContainerName is the name the file gives its container, if any.
	ContainerName string `json:"-"`
	// Shares are the services whose network, IPC or PID namespace it uses: its
	// containers are cut off when theirs are replaced. Needs are those it starts
	// after, Shares included.
	Shares, Needs []string `json:"-"`
	// SharesByName: it names the container of one of Shares, which Compose then
	// does not know it follows.
	SharesByName bool `json:"-"`
}

// Images returns the image of each service, after interpolation: none when the
// file cannot be read.
func (m *Manager) Images(ctx context.Context, name string, composeYAML, env []byte) []ServiceImage {
	out := []ServiceImage{}
	project, _, err := m.parse(ctx, name, composeYAML, env)
	if err != nil || project == nil {
		return out
	}
	tasks := map[string]bool{}
	for _, s := range project.Services {
		for service, d := range s.DependsOn {
			if d.Condition == types.ServiceConditionCompletedSuccessfully {
				tasks[service] = true
			}
		}
	}
	for _, service := range slices.Sorted(maps.Keys(project.Services)) {
		s := project.Services[service]
		i := ServiceImage{Service: service, Image: s.Image, PullPolicy: s.PullPolicy, Task: tasks[service],
			ContainerName: s.ContainerName}
		i.Shares, i.SharesByName = sharedBy(project, s)
		i.Needs = slices.Concat(i.Shares, slices.Collect(maps.Keys(s.DependsOn)))
		slices.Sort(i.Needs)
		i.Needs = slices.Compact(i.Needs)
		out = append(out, i)
	}
	return out
}

// sharedBy returns the services of the project whose namespaces s uses, named as
// services or, when byName is set, some by their containers.
func sharedBy(project *types.Project, s types.ServiceConfig) (out []string, byName bool) {
	for _, mode := range []string{s.NetworkMode, s.Ipc, s.Pid} {
		if name, ok := strings.CutPrefix(mode, types.ServicePrefix); ok {
			out = append(out, name)
		} else if container, ok := strings.CutPrefix(mode, types.ContainerPrefix); ok {
			for name, other := range project.Services {
				number, byDefault := strings.CutPrefix(container, project.Name+"-"+name+"-")
				if _, err := strconv.Atoi(number); container == other.ContainerName || other.ContainerName == "" && byDefault && err == nil {
					out, byName = append(out, name), byName || name != s.Name
				}
			}
		}
	}
	slices.Sort(out)
	return slices.DeleteFunc(slices.Compact(out), func(name string) bool { return name == s.Name }), byName
}

// Check loads a stack and returns its policy findings without deploying.
func (m *Manager) Check(ctx context.Context, name string, composeYAML, env []byte) ([]Violation, error) {
	_, vs, err := m.Load(ctx, name, composeYAML, env)
	if vs == nil {
		vs = []Violation{}
	}
	return vs, err
}
