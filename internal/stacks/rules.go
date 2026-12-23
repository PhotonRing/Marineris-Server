package stacks

import (
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
)

// The rules of the settings whose classification depends on the value. Those
// of a container apply to services and to pre_start hooks alike.

func checkServices(c *checker, _ string, v reflect.Value) {
	services := v.Interface().(types.Services)
	for _, name := range slices.Sorted(maps.Keys(services)) {
		s := services[name]
		c.service = name
		start := len(c.out)
		c.fields("", reflect.ValueOf(s))
		c.out = append(c.out[:start], withoutInherited(c.out[start:])...)
	}
	c.service = ""
}

// checkHooks refuses the pre_start hooks by their command: Compose gives them the
// volumes of their service with volumes_from. What is in them is judged all the
// same.
func checkHooks(c *checker, setting string, hooks []types.PreStartHook) {
	for _, h := range hooks {
		c.report(Refused, setting, strings.Join(h.Command, " "), "'pre_start' cannot work here: Compose shares the volumes of the service with the hook, which the socket proxy always refuses")
	}
}

// withoutInherited drops the findings a pre_start hook has only because its
// service has them: Compose gives a hook the settings of its service.
func withoutInherited(found []Violation) []Violation {
	type setting struct{ name, value string }
	own := map[setting]bool{}
	for _, v := range found {
		own[setting{v.Setting, v.Value}] = true
	}
	return slices.DeleteFunc(slices.Clone(found), func(v Violation) bool {
		name, hook := strings.CutPrefix(v.Setting, hookPrefix)
		return hook && own[setting{name, v.Value}]
	})
}

// Names Marineris's own containers answer to. Docker gives a container every
// name written for it (service, container, hostname, aliases) on each of its
// networks, the apps network included.
var (
	ownNames      = []string{"marineris", "authelia", "crowdsec"}
	ownNamePrefix = "marineris-"
)

// dnsName writes a name as DNS compares it.
func dnsName(name string) string {
	return strings.TrimRight(strings.ToLower(name), ".")
}

// checkName refuses the names of Marineris to the containers of a stack. The
// first label decides: a server's search domain completes a short name. A host
// of the portal is refused as a whole: "auth" alone is free.
func checkName(c *checker, setting, name string) {
	if c.pol.PortalHosts[dnsName(name)] {
		c.report(Refused, setting, name, fmt.Sprintf("the name %q is reserved for the sign-in portal", name))
		return
	}
	label, _, _ := strings.Cut(dnsName(name), ".")
	if slices.Contains(ownNames, label) || strings.HasPrefix(label, ownNamePrefix) {
		c.report(Refused, setting, name, fmt.Sprintf("the name %q is reserved for Marineris itself", name))
	}
}

func checkAliases(c *checker, setting string, aliases []string) {
	for _, name := range aliases {
		checkName(c, setting, name)
	}
}

func checkContainerName(c *checker, setting, name string) {
	if slices.Contains(c.pol.ReservedNames, dnsName(name)) {
		c.report(Refused, setting, name, fmt.Sprintf("the name %q is reserved for Marineris itself", name))
		return
	}
	checkName(c, setting, name)
}

func checkExtends(c *checker, setting string, e *types.ExtendsConfig) {
	if e.File != "" {
		c.report(Refused, setting, e.File, "'extends' from another file is not supported")
	}
}

// Capabilities that stay inside the container. Any other one is unsafe.
var harmlessCaps = map[string]bool{
	"AUDIT_WRITE": true, "BLOCK_SUSPEND": true, "CHOWN": true, "FOWNER": true, "FSETID": true, "IPC_LOCK": true,
	"IPC_OWNER": true, "KILL": true, "LEASE": true, "LINUX_IMMUTABLE": true, "MKNOD": true, "NET_BIND_SERVICE": true,
	"NET_BROADCAST": true, "NET_RAW": true, "SETFCAP": true, "SETGID": true, "SETPCAP": true, "SETUID": true,
	"SYS_CHROOT": true, "SYS_NICE": true, "SYS_PACCT": true, "SYS_RESOURCE": true, "SYS_TTY_CONFIG": true, "WAKE_ALARM": true,
}

func checkCapabilities(c *checker, setting string, caps []string) {
	for _, name := range caps {
		name = strings.TrimPrefix(strings.ToUpper(name), "CAP_")
		if !harmlessCaps[name] {
			c.report(Unsafe, setting, name, fmt.Sprintf("capability %s grants control over the host", name))
		}
	}
}

// checkNamespace judges a namespace of the container (pid, ipc...). Its own,
// or that of another service of the stack, is allowed; that of a container of
// Marineris is refused.
func checkNamespace(own ...string) func(c *checker, setting, mode string) {
	return func(c *checker, setting, mode string) {
		marineris, isMarineris := c.ownContainer(mode)
		switch {
		case isMarineris:
			c.report(Refused, setting, mode, "a namespace of the container "+marineris.Name+", reserved for Marineris itself")
		case slices.Contains(own, mode), strings.HasPrefix(mode, types.ServicePrefix):
		case mode == "host":
			c.report(Unsafe, setting, mode, "shares a host namespace with the container")
		case strings.HasPrefix(mode, types.ContainerPrefix):
			c.report(Unsafe, setting, mode, "joins a namespace of another container")
		default:
			c.report(Unsafe, setting, mode, "namespace that Marineris does not know")
		}
	}
}

// ownContainer returns the container of Marineris that a mode such as
// "container:<name or ID>" leads to.
func (c *checker) ownContainer(mode string) (Existing, bool) {
	ref, ok := strings.CutPrefix(mode, types.ContainerPrefix)
	if !ok {
		return Existing{}, false
	}
	return findOwn(c.pol.Containers, strings.TrimPrefix(ref, "/"))
}

// checkNetworks judges the networks a container joins, by their final name.
func checkNetworks(c *checker, setting string, joined map[string]*types.ServiceNetworkConfig) {
	for _, key := range slices.Sorted(maps.Keys(joined)) {
		c.checkNetwork(setting, c.project.Networks[key].Name)
	}
}

// checkNetwork judges what a container is connected to: Compose gives Docker
// the name of a joined network and network_mode the same way.
func (c *checker) checkNetwork(setting, ref string) {
	const useApps = " is reserved for Marineris itself; to publish a service with a route, use the apps network (%s)"
	if strings.HasPrefix(ref, types.ContainerPrefix) {
		if own, found := c.ownContainer(ref); found {
			c.report(Refused, setting, ref, "the network of the container "+own.Name+fmt.Sprintf(useApps, c.pol.AppsNetwork))
		} else {
			c.report(Unsafe, setting, ref, "joins a namespace of another container")
		}
		return
	}
	if own, found := findOwn(c.pol.Networks, ref); found {
		c.report(Refused, setting, ref, fmt.Sprintf("network %q", own.Name)+fmt.Sprintf(useApps, c.pol.AppsNetwork))
		return
	}
	if _, host := find(c.pol.Networks, ref, func(n Existing) bool { return n.Name == "host" }); host || ref == "host" {
		c.report(Unsafe, setting, "host", "shares a host namespace with the container")
	}
}

func checkDevices(c *checker, setting string, devices []types.DeviceMapping) {
	for _, d := range devices {
		value := d.Source + ":" + d.Target + ":" + d.Permissions
		if strings.Count(value, ":") != 2 {
			value = canonical(reflect.ValueOf(d))
		}
		c.report(Unsafe, setting, value, "direct access to host devices")
	}
}

// checkSecurityOptions allows the options that only add a protection.
func checkSecurityOptions(c *checker, setting string, options []string) {
	for _, o := range options {
		if i := strings.IndexAny(o, "=:"); i >= 0 {
			o = o[:i] + "=" + o[i+1:]
		}
		switch o {
		case "no-new-privileges", "no-new-privileges=true", "apparmor=docker-default", "seccomp=builtin":
		default:
			c.report(Unsafe, setting, o, "security option that can disable a protection")
		}
	}
}

func checkRuntime(c *checker, setting, name string) {
	if name != "runc" {
		c.report(Unsafe, setting, name, fmt.Sprintf("custom runtime %q", name))
	}
}

func checkAnnotations(c *checker, setting string, m types.Mapping) {
	eachOption(c, setting, m, "annotation that can change how the container is run", func(key, _ string) bool {
		return strings.HasPrefix(key, "org.opencontainers.image.")
	})
}

func checkStorageOptions(c *checker, setting string, m map[string]string) {
	eachOption(c, setting, m, "storage option that Marineris does not know", func(key, _ string) bool { return key == "size" })
}

// checkSysctls allows the kernel settings a container has its own copy of.
func checkSysctls(c *checker, setting string, m types.Mapping) {
	eachOption(c, setting, m, "kernel setting that can change the whole host", func(key, _ string) bool {
		for _, own := range []string{"net.", "fs.mqueue.", "kernel.msg", "kernel.shm"} {
			if strings.HasPrefix(key, own) {
				return true
			}
		}
		return key == "kernel.sem" || key == "kernel.domainname"
	})
}

// eachOption reports the options that are not harmless as unsafe, one by one.
func eachOption[M ~map[string]string](c *checker, setting string, m M, why string, harmless func(key, value string) bool) {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if !harmless(k, m[k]) {
			c.report(Unsafe, setting, k+"="+m[k], why)
		}
	}
}

// Logging drivers that keep the logs on the server, and the options they take.
// The other drivers make Docker itself open files, sockets or connections.
var (
	localLogDrivers = []string{"", "json-file", "local", "journald", "none"}
	localLogOptions = []string{"max-size", "max-file", "compress", "labels", "labels-regex", "env", "env-regex", "tag", "mode", "max-buffer-size"}
)

func checkLogging(c *checker, setting string, l *types.LoggingConfig) {
	harmless := slices.Contains(localLogDrivers, l.Driver)
	for k := range l.Options {
		harmless = harmless && slices.Contains(localLogOptions, k)
	}
	if !harmless {
		c.report(Unsafe, setting, canonical(reflect.ValueOf(l)), "logging that makes Docker open files or connections on the host")
	}
}

func checkLabels[M ~map[string]string](c *checker, setting string, labels M) {
	if v, ok := labels[systemLabel]; ok {
		c.report(Refused, setting, systemLabel+"="+v, "the "+systemLabel+" label is reserved for Marineris itself")
	}
}

func checkEnvFiles(c *checker, setting string, files []types.EnvFile) {
	for _, f := range files {
		checkFile(c, setting, f.Path)
	}
}

func checkLabelFiles(c *checker, setting string, files []string) {
	for _, f := range files {
		checkFile(c, setting, f)
	}
}

func checkFile(c *checker, setting, path string) {
	if !within(path, c.pol.StackDir) {
		c.report(Refused, setting, path, fmt.Sprintf("file %q must be inside the stack directory", path))
	}
}

// checkMounts judges what a container mounts. The volumes the file declares
// are judged there (checkVolumes).
func checkMounts(c *checker, setting string, mounts []types.ServiceVolumeConfig) {
	for _, m := range mounts {
		switch m.Type {
		case types.VolumeTypeBind:
			if v := checkBind(m.Source, c.pol); !v.allows() {
				c.add(setting, m.String(), v)
			} else if m.Bind != nil && strings.HasSuffix(m.Bind.Propagation, types.PropagationShared) {
				c.report(Unsafe, setting, m.String(), sharedMount)
			}
		case types.VolumeTypeVolume:
			// Compose lets a pre_start hook use a volume the file does not
			// declare, and gives Docker the name as it is written.
			if _, declared := c.project.Volumes[m.Source]; m.Source == "" || declared {
				continue
			}
			if why := c.refusedVolume(m.Source); why != "" {
				c.report(Refused, setting, m.String(), why)
			} else {
				c.checkLockedVolume(setting+"."+m.Source, m.Source)
				c.checkExistingVolume(setting+"."+m.Source, m.Source)
			}
		case types.VolumeTypeTmpfs, types.VolumeTypeImage:
		default:
			c.report(Unsafe, setting, m.Type+":"+m.String(), "type of mount that Marineris does not know")
		}
	}
}

// checkAPISocket judges use_api_socket as the bind mount Compose makes of it.
// Compose also hands over the registry credentials it knows: Marineris gives
// it none (Manager.compose).
func checkAPISocket(c *checker, setting string, _ bool) {
	c.add(setting, "true", judgeDockerAccess(c.pol))
}

const sharedMount = "what the container mounts there appears on the host"

// checkVolumes judges the volumes a file declares, used or not: by what the
// file says, and by what Docker says of those that exist, because Compose uses
// them as they are.
func checkVolumes(c *checker, setting string, v reflect.Value) {
	volumes := v.Interface().(types.Volumes)
	for _, key := range slices.Sorted(maps.Keys(volumes)) {
		at := setting + "." + key
		start := len(c.out)
		c.enter(at, reflect.ValueOf(volumes[key]))
		declared := slices.Clone(c.out[start:])
		if c.refusedVolume(volumes[key].Name) != "" {
			continue // reported with its name
		}
		if !c.checkLockedVolume(volumeNameSetting(key), volumes[key].Name) {
			c.checkVolumeOwner(key, volumes[key])
		}
		existing := len(c.out)
		c.checkExistingVolume(at, volumes[key].Name)
		c.out = append(c.out[:existing], slices.DeleteFunc(slices.Clone(c.out[existing:]), func(v Violation) bool {
			return slices.ContainsFunc(declared, func(d Violation) bool { return d.Setting == v.Setting && d.Value == v.Value })
		})...)
	}
}

var volumeName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

func checkVolumeName(c *checker, setting, name string) {
	if why := c.refusedVolume(name); why != "" {
		c.report(Refused, setting, name, why)
	}
}

// refusedVolume tells why no stack uses the volume of this final name: it is
// Marineris's, a later version could make it so, or Docker would read the name
// as a path of the host. One that exists under such a name without being
// Marineris's stays usable: refusing it would cut a stack from its data.
func (c *checker) refusedVolume(name string) string {
	if name != "" && !volumeName.MatchString(name) {
		return fmt.Sprintf("%q is not a volume name", name)
	}
	if v, found := c.existingVolume(name); found && v.Own || !found && ownVolumeName(name, c.pol.OwnProjects) {
		return fmt.Sprintf("the volume %q is reserved for Marineris itself", name)
	}
	return ""
}

func (c *checker) existingVolume(name string) (Volume, bool) {
	i := slices.IndexFunc(c.pol.Volumes, func(v Volume) bool { return v.Name == name })
	if i < 0 {
		return Volume{}, false
	}
	return c.pol.Volumes[i], true
}

// checkExistingVolume judges a volume that exists by its real driver and
// options, whatever the file says of it.
func (c *checker) checkExistingVolume(setting, name string) {
	v, found := c.existingVolume(name)
	if !found {
		return
	}
	start := len(c.out)
	checkVolumeDriver(c, setting+".driver", v.Driver)
	if len(v.Options) > 0 {
		checkVolumeOptions(c, setting+".driver_opts", v.Options)
	}
	for i := range c.out[start:] {
		f := &c.out[start+i]
		f.Message = fmt.Sprintf("the volume %q already exists: %s", name, f.Message)
	}
}

func checkVolumeDriver(c *checker, setting, driver string) {
	if driver != "local" {
		c.report(Unsafe, setting, driver, "volume driver that Marineris does not know")
	}
}

// isBound tells whether a volume is a folder of the host: Docker then ignores
// its type.
func isBound(options map[string]string) bool {
	flags := strings.Split(options["o"], ",")
	return slices.Contains(flags, "bind") || slices.Contains(flags, "rbind")
}

// checkVolumeOptions allows network shares, memory, and the folders of the
// host that a bind mount may use.
func checkVolumeOptions(c *checker, setting string, options types.Options) {
	found := verdict{level: Unsafe, why: "volume that can hold a disk or a folder of the host"}
	bound := isBound(options)
	harmless := bound || slices.Contains([]string{"nfs", "nfs4", "cifs", "tmpfs"}, options["type"])
	for key := range options {
		harmless = harmless && slices.Contains([]string{"type", "o", "device"}, key)
	}
	for flag := range strings.SplitSeq(options["o"], ",") {
		switch trimmed := strings.TrimSpace(flag); trimmed {
		case "bind", "rbind":
			harmless = harmless && flag == trimmed // Docker does not trim it.
		case "move", "remount":
			harmless = false
		case "shared", "rshared":
			if harmless {
				harmless, found.why = false, sharedMount
			}
		}
	}
	if bound {
		if v := checkBind(options["device"], c.pol); !v.allows() {
			harmless, found = false, v
		}
	} else if !harmless && c.namesOwnPath(options) {
		found = refusal("volume that reaches the files of Marineris itself")
	}
	if !harmless {
		c.add(setting, canonical(reflect.ValueOf(options)), found)
	}
}

// namesOwnPath tells whether the options of a volume (the layers of an
// overlay...) name a folder or file of Marineris.
func (c *checker) namesOwnPath(options map[string]string) bool {
	paths := strings.FieldsFunc(options["o"], func(r rune) bool { return strings.ContainsRune(",=:", r) })
	return slices.ContainsFunc(append(paths, options["device"]), func(p string) bool {
		return !within(p, c.pol.StacksDir) && reachesOwnPath(p, c.pol)
	})
}

func checkNetworkDriver(c *checker, setting, driver string) {
	if !slices.Contains([]string{"default", "bridge", "macvlan", "ipvlan", "overlay", "none", "null"}, driver) {
		c.report(Unsafe, setting, driver, "network driver that gives access to the host or that Marineris does not know")
	}
}

func checkIPAMDriver(c *checker, setting, driver string) {
	if driver != "default" {
		c.report(Unsafe, setting, driver, "address driver that Marineris does not know")
	}
}

// Options of a network that only change the network itself.
var harmlessNetworkOptions = []string{
	"com.docker.network.driver.mtu", "com.docker.network.container_iface_prefix",
	"com.docker.network.bridge.enable_icc", "com.docker.network.bridge.enable_ip_masquerade",
	"com.docker.network.bridge.gateway_mode_ipv4", "com.docker.network.bridge.gateway_mode_ipv6",
	"com.docker.network.bridge.host_binding_ipv4", "com.docker.network.bridge.inhibit_ipv4",
	"macvlan_mode", "ipvlan_mode", "ipvlan_flag",
}

// physicalInterface matches the usual names of a network card, with its VLAN.
var physicalInterface = regexp.MustCompile(`^(eth|en|wl|bond)[a-z0-9]*(\.[0-9]+)?$`)

func checkNetworkOptions(c *checker, setting string, options types.Options) {
	rest := maps.Clone(options)
	for _, key := range []string{"parent", "com.docker.network.bridge.name"} {
		// Docker names the interface of a network after its ID.
		id, isBridge := strings.CutPrefix(options[key], "br-")
		if own, found := findOwn(c.pol.Networks, id); isBridge && found {
			c.report(Refused, setting, key+"="+options[key], fmt.Sprintf("network %q is reserved for Marineris itself", own.Name))
			delete(rest, key)
		}
	}
	eachOption(c, setting, rest, "option that can connect the network to an interface of the host", func(key, value string) bool {
		return slices.Contains(harmlessNetworkOptions, key) || key == "parent" && physicalInterface.MatchString(value)
	})
}

func checkEndpointOptions(c *checker, setting string, options types.Options) {
	eachOption(c, setting, options, "network option that Marineris does not know", func(key, _ string) bool {
		return key == "com.docker.network.endpoint.sysctls" || key == "com.docker.network.endpoint.ifname"
	})
}
