// Package docker wraps the Docker Engine API. Marineris only ever talks to
// Docker through the socket proxy, which allow-lists the endpoints below; the
// raw Docker socket is never mounted into the Marineris container.
package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/photonring/marineris-server/internal/validate"
)

// Labels used by Marineris.
const (
	// SystemLabel marks the containers and volumes of the Marineris stack
	// itself. On a container it is not enough: an image can carry it (own).
	SystemLabel  = "io.marineris.system"
	HelperLabel  = "io.marineris.helper"
	ProjectLabel = "com.docker.compose.project"
	ServiceLabel = "com.docker.compose.service"
	// Where Compose read the project of a container, on the host.
	projectDirLabel   = "com.docker.compose.project.working_dir"
	projectFilesLabel = "com.docker.compose.project.config_files"
	projectEnvLabel   = "com.docker.compose.project.environment_file"
	configHashLabel   = "com.docker.compose.config-hash"
	oneOffLabel       = "com.docker.compose.oneoff"
)

// ErrProtected is returned for forbidden actions on system containers.
var ErrProtected = errors.New("docker: this is a Marineris system container; only restart is allowed")

// Client is a Docker API client.
type Client struct {
	api *client.Client
	// streams is api without its time limit, for the answers that never end and for
	// the starts.
	streams     *client.Client
	appsNetwork string
	ownNames    []string
}

// New returns a client for the given Docker host (e.g. tcp://socket-proxy:2375).
// ownNames are the names of Marineris's containers, which no stack can take.
func New(host, appsNetwork string, ownNames []string) (*Client, error) {
	api, err := client.New(client.WithHost(host), client.WithTimeout(5*time.Minute))
	if err != nil {
		return nil, err
	}
	streams, err := client.New(client.WithHost(host))
	if err != nil {
		return nil, err
	}
	return &Client{api: api, streams: streams, appsNetwork: appsNetwork, ownNames: ownNames}, nil
}

// API exposes the underlying client.
func (c *Client) API() *client.Client { return c.api }

// Ping checks connectivity to the Docker API.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.api.Ping(ctx, client.PingOptions{})
	return err
}

// Container is a summary of a container for the UI.
type Container struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Image string `json:"image"`
	// ImageID is the image it runs, wherever the name points to by now.
	ImageID string `json:"-"`
	State   string `json:"state"`
	Status  string `json:"status"`
	Health  string `json:"health,omitempty"`
	Created int64  `json:"created"`
	Ports   []int  `json:"ports"`
	Stack   string `json:"stack,omitempty"`
	Service string `json:"service,omitempty"` // compose service
	// OneOff is set for a container of "docker compose run": it has the image of
	// its service, for a task of its own.
	OneOff   bool     `json:"-"`
	Networks []string `json:"networks"`
	// NetworkMode is "host", "none", "container:" and the ID or the name of
	// another container, or a network. Inspect leaves it empty.
	NetworkMode string `json:"-"`
	// System is set for the containers of Marineris itself (own). They can be
	// restarted but never stopped or removed from the UI, so the admin cannot
	// lock themselves out.
	System bool `json:"system"`
	// Helper marks the short-lived containers of Run.
	Helper bool `json:"-"`
	// Mounts are the folders and files of the host bound into the container.
	Mounts []Mount `json:"-"`
	// ProjectDir is the folder of its Compose project on the host, and
	// ProjectFiles the compose and environment files it was started with.
	ProjectDir   string   `json:"-"`
	ProjectFiles []string `json:"-"`
	// Routable is true when Caddy can reach the container (it is attached
	// to the apps network).
	Routable bool `json:"routable"`
}

// Mount is a folder or file of the host bound into a container.
type Mount struct{ Source, Destination string }

// labelled tells whether a container says it is one of Marineris's.
func labelled(labels map[string]string) bool { return labels[SystemLabel] == "true" }

// ownProjects returns the Compose projects of the containers that have the
// label and one of Marineris's names.
func (c *Client) ownProjects(items []container.Summary) map[string]bool {
	projects := map[string]bool{}
	for _, s := range items {
		if p := s.Labels[ProjectLabel]; p != "" && labelled(s.Labels) && slices.Contains(c.ownNames, nameOf(s.Names)) {
			projects[p] = true
		}
	}
	return projects
}

// own is the one answer to "is this container Marineris's?". The label can come
// from an image, so it counts together with what no stack can have: one of
// Marineris's names, or its Compose project. The project is for the short time
// Compose gives a container another name, while it replaces it.
func (c *Client) own(name string, labels map[string]string, projects map[string]bool) bool {
	return labelled(labels) && (slices.Contains(c.ownNames, name) || projects[labels[ProjectLabel]])
}

// inspectedOwn is own for a container that was inspected.
func (c *Client) inspectedOwn(ctx context.Context, in container.InspectResponse) (bool, error) {
	if in.Config == nil || !labelled(in.Config.Labels) {
		return false, nil
	}
	name := strings.TrimPrefix(in.Name, "/")
	if c.own(name, in.Config.Labels, nil) {
		return true, nil
	}
	res, err := c.api.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return false, err
	}
	return c.own(name, in.Config.Labels, c.ownProjects(res.Items)), nil
}

// nameOf returns the name of a container among those Docker lists, which can
// also be links from other containers ("/other/alias").
func nameOf(names []string) string {
	for _, n := range names {
		if n = strings.TrimPrefix(n, "/"); !strings.Contains(n, "/") {
			return n
		}
	}
	return ""
}

func projectFiles(labels map[string]string) []string {
	return strings.FieldsFunc(labels[projectFilesLabel]+","+labels[projectEnvLabel], func(r rune) bool { return r == ',' })
}

// HolderHash takes the place of the hash of its definition on a holder: a
// container that never runs, and only keeps the volumes without a name of a stack
// until its next deployment (package stacks).
const HolderHash = "holder"

// IsHolder tells the holders. Compose writes the hash of the containers it makes
// itself, whatever their file or image says, and what has run is never one: no
// stack hides a container this way.
func IsHolder(c container.Summary) bool {
	return c.Labels[configHashLabel] == HolderHash && c.State == container.StateCreated
}

// healthIn reads the health of a container in its status ("Up 2 days (healthy)"):
// before Docker 29, its list says it nowhere else.
func healthIn(status string) string {
	for text, health := range map[string]string{"(healthy)": "healthy", "(unhealthy)": "unhealthy", "(health: starting)": "starting"} {
		if strings.HasSuffix(status, text) {
			return health
		}
	}
	return ""
}

// List returns every container, running or not, without the holders: a stack
// that only has these is stopped, and they are not apps to start.
func (c *Client) List(ctx context.Context) ([]Container, error) {
	res, err := c.api.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return nil, err
	}
	projects := c.ownProjects(res.Items)
	out := make([]Container, 0, len(res.Items))
	for _, s := range res.Items {
		if IsHolder(s) {
			continue
		}
		name := nameOf(s.Names)
		ct := Container{
			ID:           s.ID,
			Name:         name,
			Image:        s.Image,
			ImageID:      s.ImageID,
			State:        string(s.State),
			Status:       s.Status,
			Created:      s.Created,
			Stack:        s.Labels[ProjectLabel],
			Service:      s.Labels[ServiceLabel],
			OneOff:       s.Labels[oneOffLabel] == "True",
			System:       c.own(name, s.Labels, projects),
			Helper:       s.Labels[HelperLabel] == "true",
			NetworkMode:  s.HostConfig.NetworkMode,
			ProjectDir:   s.Labels[projectDirLabel],
			ProjectFiles: projectFiles(s.Labels),
		}
		if s.Health != nil {
			ct.Health = string(s.Health.Status)
		} else {
			ct.Health = healthIn(s.Status)
		}
		for _, m := range s.Mounts {
			if m.Type == mount.TypeBind {
				ct.Mounts = append(ct.Mounts, Mount{Source: m.Source, Destination: m.Destination})
			}
		}
		ports := map[int]bool{}
		for _, p := range s.Ports {
			if p.Type == "tcp" || p.Type == "" {
				ports[int(p.PrivatePort)] = true
			}
		}
		for p := range ports {
			ct.Ports = append(ct.Ports, p)
		}
		sort.Ints(ct.Ports)
		if s.NetworkSettings != nil {
			for n := range s.NetworkSettings.Networks {
				ct.Networks = append(ct.Networks, n)
				if n == c.appsNetwork {
					ct.Routable = true
				}
			}
			sort.Strings(ct.Networks)
		}
		if ct.Networks == nil {
			ct.Networks = []string{}
		}
		if ct.Ports == nil {
			ct.Ports = []int{}
		}
		out = append(out, ct)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Detail is the inspected state of a container. Environment variable values
// are redacted: they often contain credentials.
type Detail struct {
	Container
	Command       []string          `json:"command"`
	Env           []string          `json:"env"`
	Labels        map[string]string `json:"labels"`
	Mounts        []string          `json:"mounts"`
	RestartPolicy string            `json:"restart_policy"`
	ExposedPorts  []int             `json:"exposed_ports"`
	StartedAt     string            `json:"started_at"`
	ExitCode      int               `json:"exit_code"`
	// Error is why its last start failed, "" when it did not, as Docker says it: it
	// may hold an address, or a part of a password.
	Error string `json:"-"`
	// FinishedAt is when it last stopped, zero when it never has.
	FinishedAt time.Time `json:"-"`
	// RestartCount counts the restarts of its restart policy.
	RestartCount int `json:"-"`
	// Healthcheck is nil when it has none.
	Healthcheck *Healthcheck `json:"-"`
}

// Healthcheck is how often Docker checks a container, from its image and its
// compose file. A zero is Docker's default.
type Healthcheck struct {
	StartPeriod, Interval, Timeout time.Duration
	Retries                        int
}

func checkRef(ref string) error {
	if err := validate.ContainerName(ref); err != nil {
		return fmt.Errorf("docker: invalid container reference: %w", err)
	}
	return nil
}

// Inspect returns details of a container.
func (c *Client) Inspect(ctx context.Context, ref string) (*Detail, error) {
	if err := checkRef(ref); err != nil {
		return nil, err
	}
	res, err := c.api.ContainerInspect(ctx, ref, client.ContainerInspectOptions{})
	if err != nil {
		return nil, err
	}
	in := res.Container
	d := &Detail{
		Container: Container{
			ID:       in.ID,
			ImageID:  in.Image,
			Name:     strings.TrimPrefix(in.Name, "/"),
			Networks: []string{},
			Ports:    []int{},
		},
		Command:      []string{},
		Env:          []string{},
		Mounts:       []string{},
		ExposedPorts: []int{},
		RestartCount: in.RestartCount,
	}
	if in.Config != nil {
		d.Image = in.Config.Image
		d.Labels = in.Config.Labels
		d.Stack = in.Config.Labels[ProjectLabel]
		d.Service = in.Config.Labels[ServiceLabel]
		if d.System, err = c.inspectedOwn(ctx, in); err != nil {
			return nil, err
		}
		d.Helper = in.Config.Labels[HelperLabel] == "true"
		if h := in.Config.Healthcheck; h != nil && len(h.Test) > 0 && h.Test[0] != "NONE" {
			d.Healthcheck = &Healthcheck{StartPeriod: h.StartPeriod, Interval: h.Interval, Timeout: h.Timeout, Retries: h.Retries}
		}
		d.Command = append(append(d.Command, in.Config.Entrypoint...), in.Config.Cmd...)
		for _, e := range in.Config.Env {
			k, _, _ := strings.Cut(e, "=")
			d.Env = append(d.Env, k+"=••••")
		}
		for p := range in.Config.ExposedPorts {
			if p.Proto() == network.TCP {
				d.ExposedPorts = append(d.ExposedPorts, int(p.Num()))
			}
		}
		sort.Ints(d.ExposedPorts)
		d.Ports = d.ExposedPorts
	}
	if in.State != nil {
		d.State = string(in.State.Status)
		d.StartedAt = in.State.StartedAt
		d.ExitCode = in.State.ExitCode
		d.Error = in.State.Error
		d.FinishedAt, _ = time.Parse(time.RFC3339Nano, in.State.FinishedAt) // "0001-01-01T00:00:00Z" is zero
		if in.State.Health != nil {
			d.Health = string(in.State.Health.Status)
		}
	}
	if in.HostConfig != nil {
		d.RestartPolicy = string(in.HostConfig.RestartPolicy.Name)
	}
	for _, m := range in.Mounts {
		src := m.Source
		if m.Type == mount.TypeVolume {
			src = m.Name
		}
		d.Mounts = append(d.Mounts, fmt.Sprintf("%s:%s (%s)", src, m.Destination, m.Type))
	}
	if in.NetworkSettings != nil {
		for n := range in.NetworkSettings.Networks {
			d.Networks = append(d.Networks, n)
			if n == c.appsNetwork {
				d.Routable = true
			}
		}
		sort.Strings(d.Networks)
	}
	return d, nil
}

func (c *Client) system(ctx context.Context, ref string) (bool, error) {
	res, err := c.api.ContainerInspect(ctx, ref, client.ContainerInspectOptions{})
	if err != nil {
		return false, err
	}
	return c.inspectedOwn(ctx, res.Container)
}

// startLimit is how long Docker may take to start a container. It mounts the volumes
// first: about three minutes for an NFS share whose machine does not answer, and the
// containers that use the same one wait for each other. It stays under what the server
// gives an answer (WriteTimeout), so that the error is told.
const startLimit = 14 * time.Minute

// Action performs start, stop or restart on a container.
func (c *Client) Action(ctx context.Context, ref, action string) error {
	if err := checkRef(ref); err != nil {
		return err
	}
	starting, cancel := context.WithTimeout(ctx, startLimit)
	defer cancel()
	switch action {
	case "start", "stop":
		sys, err := c.system(ctx, ref)
		if err != nil {
			return err
		}
		if sys && action == "stop" {
			return ErrProtected
		}
		if action == "start" {
			_, err = c.streams.ContainerStart(starting, ref, client.ContainerStartOptions{})
		} else {
			if _, err = c.api.ContainerStop(ctx, ref, client.ContainerStopOptions{}); err == nil {
				// Docker answers before its list shows the container stopped, and an
				// inspection waits for that: a start that follows at once must know
				// that it starts it. One removed as it stops is not found, rightly.
				_, _ = c.api.ContainerInspect(ctx, ref, client.ContainerInspectOptions{})
			}
		}
		return err
	case "restart":
		_, err := c.streams.ContainerRestart(starting, ref, client.ContainerRestartOptions{})
		return err
	}
	return fmt.Errorf("docker: unknown action %q", action)
}

// Remove deletes a stopped, non-system container.
func (c *Client) Remove(ctx context.Context, ref string) error {
	if err := checkRef(ref); err != nil {
		return err
	}
	sys, err := c.system(ctx, ref)
	if err != nil {
		return err
	}
	if sys {
		return ErrProtected
	}
	_, err = c.api.ContainerRemove(ctx, ref, client.ContainerRemoveOptions{})
	return err
}

// ConnectToApps attaches a container to the apps network so Caddy can reach
// it. It is a no-op when already attached.
func (c *Client) ConnectToApps(ctx context.Context, ref string) error {
	if err := checkRef(ref); err != nil {
		return err
	}
	res, err := c.api.ContainerInspect(ctx, ref, client.ContainerInspectOptions{})
	if err != nil {
		return err
	}
	if res.Container.NetworkSettings != nil {
		if _, ok := res.Container.NetworkSettings.Networks[c.appsNetwork]; ok {
			return nil
		}
	}
	_, err = c.api.NetworkConnect(ctx, c.appsNetwork, client.NetworkConnectOptions{Container: ref})
	return err
}

// AppsEndpoint is a container's place on the apps network.
type AppsEndpoint struct {
	Joined bool
	// Aliases are the names the other containers reach it by there, besides
	// its own.
	Aliases []string
	// The rest of its settings, kept when it joins again.
	settings *network.EndpointSettings
}

// AppsEndpoint returns the place of a container on the apps network.
func (c *Client) AppsEndpoint(ctx context.Context, ref string) (AppsEndpoint, error) {
	if err := checkRef(ref); err != nil {
		return AppsEndpoint{}, err
	}
	res, err := c.api.ContainerInspect(ctx, ref, client.ContainerInspectOptions{})
	if err != nil {
		return AppsEndpoint{}, err
	}
	if res.Container.NetworkSettings == nil {
		return AppsEndpoint{}, nil
	}
	at := res.Container.NetworkSettings.Networks[c.appsNetwork]
	if at == nil {
		return AppsEndpoint{}, nil
	}
	return AppsEndpoint{Joined: true, Aliases: slices.Clone(at.Aliases), settings: at}, nil
}

// LeaveApps detaches a container from the apps network.
func (c *Client) LeaveApps(ctx context.Context, ref string) error {
	if err := checkRef(ref); err != nil {
		return err
	}
	_, err := c.api.NetworkDisconnect(ctx, c.appsNetwork, client.NetworkDisconnectOptions{Container: ref})
	return err
}

// JoinApps attaches a container to the apps network with the aliases of at,
// and the other settings it had when at was read.
func (c *Client) JoinApps(ctx context.Context, ref string, at AppsEndpoint) error {
	if err := checkRef(ref); err != nil {
		return err
	}
	to := &network.EndpointSettings{Aliases: at.Aliases}
	if at.settings != nil {
		to.IPAMConfig, to.DriverOpts, to.GwPriority = at.settings.IPAMConfig, at.settings.DriverOpts, at.settings.GwPriority
	}
	_, err := c.api.NetworkConnect(ctx, c.appsNetwork, client.NetworkConnectOptions{Container: ref, EndpointConfig: to})
	return err
}

// Network is a summary of a Docker network.
type Network struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Driver   string `json:"driver"`
	Scope    string `json:"scope"`
	Internal bool   `json:"internal"`
	Stack    string `json:"stack,omitempty"`
	// Subnets are the ranges its containers have their addresses in.
	Subnets []netip.Prefix `json:"-"`
}

// Networks lists networks.
func (c *Client) Networks(ctx context.Context) ([]Network, error) {
	res, err := c.api.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil {
		return nil, err
	}
	out := []Network{}
	for _, n := range res.Items {
		nw := Network{ID: n.ID, Name: n.Name, Driver: n.Driver, Scope: n.Scope, Internal: n.Internal, Stack: n.Labels[ProjectLabel]}
		for _, c := range n.IPAM.Config {
			if c.Subnet.IsValid() {
				nw.Subnets = append(nw.Subnets, c.Subnet)
			}
		}
		out = append(out, nw)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// SubnetsOf lists the ranges of every network that networks lists (Networks),
// whatever uses it.
func SubnetsOf(networks func(context.Context) ([]Network, error)) func(context.Context) ([]netip.Prefix, error) {
	return func(ctx context.Context) ([]netip.Prefix, error) {
		list, err := networks(ctx)
		if err != nil {
			return nil, err
		}
		var out []netip.Prefix
		for _, n := range list {
			out = append(out, n.Subnets...)
		}
		return out, nil
	}
}

// Volume is a summary of a Docker volume.
type Volume struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Mountpoint string `json:"mountpoint"`
	CreatedAt  string `json:"created_at"`
	Stack      string `json:"stack,omitempty"`
	// System is set by the label: unlike a container, a volume has no label
	// from an image.
	System bool `json:"system"`
	// Options are those of the driver; they may hold a password (CIFS).
	Options map[string]string `json:"-"`
}

// Volumes lists volumes.
func (c *Client) Volumes(ctx context.Context) ([]Volume, error) {
	res, err := c.api.VolumeList(ctx, client.VolumeListOptions{})
	if err != nil {
		return nil, err
	}
	out := []Volume{}
	for _, v := range res.Items {
		out = append(out, Volume{Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint, CreatedAt: v.CreatedAt,
			Stack: v.Labels[ProjectLabel], System: v.Labels[SystemLabel] == "true", Options: v.Options})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// RemoveVolume deletes an unused, non-system volume.
func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	if err := checkRef(name); err != nil {
		return err
	}
	vols, err := c.Volumes(ctx)
	if err != nil {
		return err
	}
	for _, v := range vols {
		if v.Name == name && v.System {
			return ErrProtected
		}
	}
	_, err = c.api.VolumeRemove(ctx, name, client.VolumeRemoveOptions{})
	return err
}

// RunSpec describes a short-lived helper container.
type RunSpec struct {
	Image string
	// User runs the container as uid:gid (never empty: helpers must not
	// run as root).
	User string
	Cmd  []string
	Env  []string
	// Binds are host:container[:ro] bind mounts.
	Binds   []string
	Timeout time.Duration
}

// Run creates a container from spec, waits for it to exit and returns its
// exit code and output. The container has no network, no capabilities and a
// read-only root filesystem, and is always removed.
func (c *Client) Run(ctx context.Context, spec RunSpec) (int64, string, error) {
	if spec.Timeout == 0 {
		spec.Timeout = 60 * time.Second
	}
	if spec.User == "" || strings.HasPrefix(spec.User, "0:") || spec.User == "0" {
		return 0, "", errors.New("docker: helper containers must run as a non-root user")
	}
	ctx, cancel := context.WithTimeout(ctx, spec.Timeout)
	defer cancel()
	created, err := c.api.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image:  spec.Image,
			User:   spec.User,
			Cmd:    spec.Cmd,
			Env:    spec.Env,
			Labels: map[string]string{HelperLabel: "true"},
		},
		HostConfig: &container.HostConfig{
			Binds:          spec.Binds,
			NetworkMode:    "none",
			CapDrop:        []string{"ALL"},
			ReadonlyRootfs: true,
			SecurityOpt:    []string{"no-new-privileges:true"},
		},
	})
	if err != nil {
		return 0, "", err
	}
	defer func() {
		rctx, rcancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer rcancel()
		_, _ = c.api.ContainerRemove(rctx, created.ID, client.ContainerRemoveOptions{Force: true})
	}()
	wait := c.api.ContainerWait(ctx, created.ID, client.ContainerWaitOptions{Condition: container.WaitConditionNextExit})
	if _, err := c.api.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		return 0, "", err
	}
	var code int64
	select {
	case res := <-wait.Result:
		code = res.StatusCode
	case err := <-wait.Error:
		return 0, "", err
	case <-ctx.Done():
		return 0, "", ctx.Err()
	}
	return code, c.outputOf(created.ID), nil
}

// outputOf returns the end of what a helper wrote, on both outputs, each line
// with its time; what could be read of it, if Docker fails.
func (c *Client) outputOf(id string) string {
	logs, err := c.api.ContainerLogs(context.Background(), id, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Timestamps: true, Tail: "200"})
	if err != nil {
		return ""
	}
	defer logs.Close()
	var out strings.Builder
	_, _ = stdcopy.StdCopy(&out, &out, io.LimitReader(logs, 2<<20))
	return out.String()
}

// Hostname returns the host name reported by the Docker daemon.
func (c *Client) Hostname(ctx context.Context) string {
	res, err := c.api.Info(ctx, client.InfoOptions{})
	if err != nil {
		return ""
	}
	return res.Info.Name
}
