package stacks

import (
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
)

// hookPrefix starts the setting of a finding in a pre_start hook.
const hookPrefix = "pre_start."

// rule is the classification of one setting.
type rule struct {
	// check reports the findings of a setting the file holds.
	check func(c *checker, setting string, v reflect.Value)
	// closed is set when the rule judges the setting as a whole: what it holds
	// needs no classification of its own.
	closed bool
}

// fields classifies the settings of one Compose object, by their YAML name.
type fields map[string]rule

var (
	// allowed settings give no control of the server, reach no file outside
	// the container's own and do not reach Marineris. The settings nested in
	// them have their own classification.
	allowed = rule{check: (*checker).enter}
	// ignored settings have no effect in Marineris.
	ignored = rule{closed: true, check: func(*checker, string, reflect.Value) {}}
)

// refused settings are never deployed.
func refused(why string) rule { return always(Refused, why) }

// unsafe settings have to be accepted.
func unsafe(why string) rule { return always(Unsafe, why) }

func always(level Level, why string) rule {
	return rule{closed: true, check: func(c *checker, setting string, v reflect.Value) {
		if v.Kind() == reflect.Slice {
			for i := range v.Len() {
				c.report(level, setting, canonical(v.Index(i)), why)
			}
			return
		}
		c.report(level, setting, canonical(v), why)
	}}
}

// judged settings depend on their value: judge reports what it finds.
func judged[T any](judge func(c *checker, setting string, v T)) rule {
	return rule{closed: true, check: func(c *checker, setting string, v reflect.Value) {
		judge(c, setting, v.Interface().(T))
	}}
}

// andInside also applies the classification of the settings nested in it.
func (r rule) andInside() rule {
	return rule{check: func(c *checker, setting string, v reflect.Value) {
		r.check(c, setting, v)
		c.enter(setting, v)
	}}
}

// settings classifies every setting a Compose file can hold. One that is not
// here is refused; TestEverySettingIsClassified names it when an update of the
// Compose library brings it. The rules that depend on the value are in
// rules.go. In doubt, a setting is unsafe.
var settings = map[reflect.Type]fields{
	reflect.TypeFor[types.Project](): {
		"name":     allowed,
		"services": rule{check: checkServices},
		"networks": allowed,
		"volumes":  rule{check: checkVolumes},
		"secrets":  allowed,
		"configs":  allowed,
		"jobs":     refused("Marineris does not run jobs"),
		"models":   refused(noModels),
	},

	reflect.TypeFor[types.ServiceConfig](): {
		"name":           judged(checkName),
		"profiles":       allowed,
		"deploy":         allowed,
		"develop":        ignored, // Marineris never watches source files.
		"restart":        allowed,
		"scale":          allowed,
		"attach":         allowed,
		"container_name": judged(checkContainerName),
		"provider":       refused("'provider' cannot work here: it needs a program that is not in Marineris"),
		"extends":        judged(checkExtends),
		"external_links": allowed,
		"links":          allowed,
		"net":            refused("'net' is obsolete: use network_mode"),
		"pre_start":      judged(checkHooks).andInside(),
		"post_start":     refused("'post_start' cannot work here: Marineris may not run commands in a container"),
		"pre_stop":       refused("'pre_stop' cannot work here: Marineris may not run commands in a container"),
	},

	// The settings a service and its pre_start hooks share.
	reflect.TypeFor[types.ContainerSpec](): {
		"annotations":         judged(checkAnnotations),
		"blkio_config":        allowed,
		"cap_add":             judged(checkCapabilities),
		"cap_drop":            allowed,
		"cgroup_parent":       unsafe("puts the container in a control group of the host, outside Docker's limits"),
		"cgroup":              judged(checkNamespace("private")),
		"cpu_count":           allowed,
		"cpu_percent":         allowed,
		"cpu_period":          allowed,
		"cpu_quota":           allowed,
		"cpu_rt_period":       allowed,
		"cpu_rt_runtime":      allowed,
		"cpus":                allowed,
		"cpuset":              allowed,
		"cpu_shares":          allowed,
		"command":             allowed,
		"configs":             allowed,
		"credential_spec":     refused("'credential_spec' cannot work here: it only exists on Windows"),
		"device_cgroup_rules": unsafe("gives access to devices of the host"),
		"devices":             judged(checkDevices),
		"dns":                 allowed,
		"dns_opt":             allowed,
		"dns_search":          allowed,
		"domainname":          allowed,
		"entrypoint":          allowed,
		"environment":         allowed,
		"env_file":            judged(checkEnvFiles).andInside(),
		"extra_hosts":         allowed,
		"group_add":           allowed,
		"gpus":                unsafe("gives access to the graphics cards of the host"),
		"hostname":            judged(checkName),
		"image":               allowed,
		"init":                allowed,
		"ipc":                 judged(checkNamespace("none", "private", "shareable")),
		"isolation":           allowed,
		"labels":              judged(checkLabels[types.Labels]),
		"label_file":          judged(checkLabelFiles),
		"logging":             judged(checkLogging).andInside(),
		"log_driver":          refused("'log_driver' is obsolete: use logging"),
		"log_opt":             refused("'log_opt' is obsolete: use logging"),
		"mem_limit":           allowed,
		"mem_reservation":     allowed,
		"memswap_limit":       allowed,
		"mem_swappiness":      allowed,
		"mac_address":         allowed,
		"models":              refused(noModels),
		"network_mode":        judged((*checker).checkNetwork),
		"networks":            judged(checkNetworks).andInside(),
		"oom_kill_disable":    allowed,
		"oom_score_adj":       allowed,
		"pid":                 judged(checkNamespace()),
		"pids_limit":          allowed,
		"platform":            allowed,
		"privileged":          unsafe("privileged mode gives the container full control of the host"),
		"pull_policy":         allowed,
		"pull_refresh_after":  allowed,
		"read_only":           allowed,
		"runtime":             judged(checkRuntime),
		"secrets":             allowed,
		"security_opt":        judged(checkSecurityOptions),
		"shm_size":            allowed,
		"stop_grace_period":   allowed,
		"stop_signal":         allowed,
		"storage_opt":         judged(checkStorageOptions),
		"sysctls":             judged(checkSysctls),
		"tmpfs":               allowed,
		"ulimits":             allowed,
		"umask":               allowed,
		"use_api_socket":      judged(checkAPISocket),
		"user":                allowed,
		"userns_mode":         judged(checkNamespace()),
		"uts":                 judged(checkNamespace()),
		"volume_driver":       refused("'volume_driver' is obsolete: declare the volume with its driver"),
		"volumes":             judged(checkMounts).andInside(),
		"volumes_from":        refused("volumes_from gives the data of another container; mount the volumes by name instead"),
		"working_dir":         allowed,
	},
	reflect.TypeFor[types.WorkloadSpec](): {
		"build":       refused("building images is not allowed; use a published image"),
		"depends_on":  allowed,
		"dockerfile":  refused("building images is not allowed; use a published image"),
		"expose":      allowed,
		"healthcheck": allowed,
		"ports":       allowed,
		"stdin_open":  allowed,
		"tty":         allowed,
	},
	reflect.TypeFor[types.PreStartHook](): {"per_replica": allowed},

	reflect.TypeFor[types.BlkioConfig](): {
		"weight": allowed, "weight_device": allowed, "device_read_bps": allowed, "device_read_iops": allowed,
		"device_write_bps": allowed, "device_write_iops": allowed,
	},
	reflect.TypeFor[types.WeightDevice]():   {"path": allowed, "weight": allowed},
	reflect.TypeFor[types.ThrottleDevice](): {"path": allowed, "rate": allowed},
	reflect.TypeFor[types.EnvFile]():        {"path": allowed, "required": allowed, "format": allowed},
	reflect.TypeFor[types.LoggingConfig]():  {"driver": allowed, "options": allowed},
	reflect.TypeFor[types.UlimitsConfig]():  {"single": allowed, "soft": allowed, "hard": allowed},
	reflect.TypeFor[types.HealthCheckConfig](): {
		"test": allowed, "timeout": allowed, "interval": allowed, "retries": allowed, "start_period": allowed,
		"start_interval": allowed, "disable": allowed,
	},
	reflect.TypeFor[types.ServiceDependency](): {"condition": allowed, "restart": allowed, "required": allowed},
	reflect.TypeFor[types.ServicePortConfig](): {
		"name": allowed, "mode": allowed, "host_ip": allowed, "target": allowed, "published": allowed,
		"protocol": allowed, "app_protocol": allowed,
	},
	reflect.TypeFor[types.ServiceNetworkConfig](): {
		"aliases":                judged(checkAliases),
		"driver_opts":            judged(checkEndpointOptions),
		"gw_priority":            allowed,
		"interface_name":         allowed,
		"ipv4_address":           allowed,
		"ipv6_address":           allowed,
		"link_local_ips":         allowed,
		"mac_address":            allowed,
		"priority":               allowed,
		"use_service_name_alias": allowed,
	},
	reflect.TypeFor[types.ServiceConfigObjConfig](): fileReference,
	reflect.TypeFor[types.ServiceSecretConfig]():    fileReference,
	reflect.TypeFor[types.ServiceVolumeConfig](): {
		"type": allowed, "source": allowed, "target": allowed, "read_only": allowed, "consistency": allowed,
		"bind": allowed, "volume": allowed, "tmpfs": allowed, "image": allowed,
	},
	reflect.TypeFor[types.ServiceVolumeBind]():   {"selinux": allowed, "propagation": allowed, "create_host_path": allowed, "recursive": allowed},
	reflect.TypeFor[types.ServiceVolumeVolume](): {"labels": judged(checkLabels[types.Mapping]), "nocopy": allowed, "subpath": allowed},
	reflect.TypeFor[types.ServiceVolumeTmpfs]():  {"size": allowed, "mode": allowed},
	reflect.TypeFor[types.ServiceVolumeImage]():  {"subpath": allowed},

	reflect.TypeFor[types.DeployConfig](): {
		"mode": allowed, "replicas": allowed, "labels": judged(checkLabels[types.Labels]), "update_config": allowed,
		"rollback_config": allowed, "resources": allowed, "restart_policy": allowed, "placement": allowed,
		"endpoint_mode": allowed,
	},
	reflect.TypeFor[types.UpdateConfig](): {
		"parallelism": allowed, "delay": allowed, "failure_action": allowed, "monitor": allowed,
		"max_failure_ratio": allowed, "order": allowed,
	},
	reflect.TypeFor[types.Resources](): {"limits": allowed, "reservations": allowed},
	reflect.TypeFor[types.Resource](): {
		"cpus":              allowed,
		"memory":            allowed,
		"pids":              allowed,
		"devices":           unsafe("gives access to graphics cards or other devices of the host"),
		"generic_resources": unsafe("reserves devices of the host"),
	},
	reflect.TypeFor[types.RestartPolicy]():        {"condition": allowed, "delay": allowed, "max_attempts": allowed, "window": allowed},
	reflect.TypeFor[types.Placement]():            {"constraints": allowed, "preferences": allowed, "max_replicas_per_node": allowed},
	reflect.TypeFor[types.PlacementPreferences](): {"spread": allowed},

	reflect.TypeFor[types.NetworkConfig](): {
		"name":        allowed, // judged where a container joins it
		"driver":      judged(checkNetworkDriver),
		"driver_opts": judged(checkNetworkOptions),
		"ipam":        allowed,
		"external":    allowed,
		"internal":    allowed,
		"attachable":  allowed,
		"labels":      judged(checkLabels[types.Labels]),
		"enable_ipv4": allowed,
		"enable_ipv6": allowed,
	},
	reflect.TypeFor[types.IPAMConfig](): {
		"driver":  judged(checkIPAMDriver),
		"config":  allowed,
		"options": unsafe("option of an address driver that Marineris does not know"),
	},
	reflect.TypeFor[types.IPAMPool](): {"subnet": allowed, "gateway": allowed, "ip_range": allowed, "aux_addresses": allowed},

	reflect.TypeFor[types.VolumeConfig](): {
		"name":        judged(checkVolumeName),
		"driver":      judged(checkVolumeDriver),
		"driver_opts": judged(checkVolumeOptions),
		"external":    allowed,
		"labels":      judged(checkLabels[types.Labels]),
	},

	reflect.TypeFor[types.SecretConfig]():    fileObject,
	reflect.TypeFor[types.ConfigObjConfig](): fileObject,
}

var fileReference = fields{"source": allowed, "target": allowed, "uid": allowed, "gid": allowed, "mode": allowed}

var fileObject = fields{
	"name":            allowed,
	"file":            judged(checkFile),
	"environment":     allowed, // read from the stack's own .env
	"content":         allowed,
	"external":        allowed,
	"labels":          judged(checkLabels[types.Labels]),
	"driver":          unsafe("driver that Marineris does not know"),
	"driver_opts":     unsafe("option of a driver that Marineris does not know"),
	"template_driver": unsafe("driver that Marineris does not know"),
}

const (
	noModels       = "'models' cannot work here: it needs a program that is not in Marineris"
	unknownSetting = "Marineris does not know this setting"
)

// checker walks a loaded project and collects its findings.
type checker struct {
	pol      Policy
	project  *types.Project
	settings map[reflect.Type]fields
	service  string // the one being walked, if any
	out      []Violation
}

func (c *checker) report(level Level, setting, value, why string) {
	c.add(setting, value, verdict{level: level, why: why})
}

// add reports what a rule says of a value, unless it allows it.
func (c *checker) add(setting, value string, v verdict) {
	if v.allows() {
		return
	}
	c.out = append(c.out, Violation{Service: c.service, Setting: setting, Value: value, Message: v.why, Level: v.level,
		DockerAccess: v.dockerAccess, VolumeOf: v.volumeOf})
}

// enter applies the classification of the objects inside a value.
func (c *checker) enter(setting string, v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			c.enter(setting, v.Elem())
		}
	case reflect.Slice:
		for i := range v.Len() {
			c.enter(setting, v.Index(i))
		}
	case reflect.Map:
		for _, k := range sortedKeys(v) {
			c.enter(setting+"."+k.String(), v.MapIndex(k))
		}
	case reflect.Struct:
		c.fields(setting+".", v)
	default: // a plain value
	}
}

// fields applies the classification of each setting an object holds.
func (c *checker) fields(prefix string, object reflect.Value) {
	known := c.settings[object.Type()]
	for i := range object.NumField() {
		f, v := object.Type().Field(i), object.Field(i)
		name, inline := yamlName(f)
		switch {
		case name == "" && !inline, isUnset(v):
		case f.Type == reflect.TypeFor[types.Extensions]():
			for _, k := range sortedKeys(v) {
				if !strings.HasPrefix(k.String(), "x-") { // Compose ignores x- keys.
					c.report(Refused, prefix+k.String(), canonical(v.MapIndex(k)), unknownSetting)
				}
			}
		case inline:
			c.fields(prefix, v)
		default:
			r, ok := known[name]
			if !ok {
				r = refused(unknownSetting)
			}
			r.check(c, prefix+name, v)
		}
	}
}

// yamlName returns the name of a field in a compose file, empty when a file
// cannot set it. The settings of an inline field belong to its parent.
func yamlName(f reflect.StructField) (name string, inline bool) {
	name, options, _ := strings.Cut(f.Tag.Get("yaml"), ",")
	switch {
	case !f.IsExported() || name == "-":
		return "", false
	case slices.Contains(strings.Split(options, ","), "inline"):
		return "", true
	case name == "":
		return strings.ToLower(f.Name), false
	}
	return name, false
}

func isUnset(v reflect.Value) bool {
	if k := v.Kind(); k == reflect.Slice || k == reflect.Map {
		return v.Len() == 0
	}
	return v.IsZero()
}

func sortedKeys(m reflect.Value) []reflect.Value {
	return slices.SortedFunc(slices.Values(m.MapKeys()), func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
}

// canonical writes a value the same way whatever the syntax and the order of
// the lists in the file. Two different values are never written the same way.
func canonical(v reflect.Value) string {
	if v.Kind() == reflect.String {
		return v.String()
	}
	return canonicalInside(v)
}

var plainValue = regexp.MustCompile(`^[\w./@=+:-]+$`)

func canonicalInside(v reflect.Value) string {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return "null"
		}
		return canonicalInside(v.Elem())
	case reflect.String:
		if s := v.String(); !plainValue.MatchString(s) {
			return strconv.Quote(s)
		}
		return v.String()
	case reflect.Slice:
		var items []string
		for i := range v.Len() {
			items = append(items, canonicalInside(v.Index(i)))
		}
		slices.Sort(items)
		return "[" + strings.Join(items, ", ") + "]"
	case reflect.Map:
		items := map[string]string{}
		for _, k := range v.MapKeys() {
			items[canonicalInside(k)] = canonicalInside(v.MapIndex(k))
		}
		return canonicalMap(items)
	case reflect.Struct:
		items := map[string]string{}
		for i := range v.NumField() {
			if name, _ := yamlName(v.Type().Field(i)); name != "" && !isUnset(v.Field(i)) {
				items[name] = canonicalInside(v.Field(i))
			}
		}
		return canonicalMap(items)
	default:
		if n, ok := v.Interface().(types.DeviceCount); ok && n == -1 {
			return "all"
		}
		return fmt.Sprint(v.Interface())
	}
}

func canonicalMap(m map[string]string) string {
	var items []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		items = append(items, k+": "+m[k])
	}
	return "{" + strings.Join(items, ", ") + "}"
}
