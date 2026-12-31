package stacks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"

	"github.com/photonring/marineris-server/internal/golden"
)

// finding is what a test expects, besides the message.
type finding struct {
	level          Level
	setting, value string
}

// One case per unsafe or refused setting of a container: each is checked on a
// service, then on a pre_start hook.
var containerCases = []struct {
	yaml string
	want finding
}{
	{"privileged: true", finding{Unsafe, "privileged", "true"}},
	{"network_mode: host", finding{Unsafe, "network_mode", "host"}},
	{"network_mode: 'container:vpn'", finding{Unsafe, "network_mode", "container:vpn"}},
	{"network_mode: 'container:marineris'", finding{Refused, "network_mode", "container:marineris"}},
	{"network_mode: marineris_ui", finding{Refused, "network_mode", "marineris_ui"}},
	{"networks: [host]", finding{Unsafe, "networks", "host"}},
	{"networks: [ui]", finding{Refused, "networks", "marineris_ui"}},
	{"networks: {default: {driver_opts: {some.option: '1'}}}", finding{Unsafe, "networks.default.driver_opts", "some.option=1"}},
	{"pid: host", finding{Unsafe, "pid", "host"}},
	{"pid: 'container:vpn'", finding{Unsafe, "pid", "container:vpn"}},
	{"ipc: host", finding{Unsafe, "ipc", "host"}},
	{"ipc: 'container:vpn'", finding{Unsafe, "ipc", "container:vpn"}},
	{"uts: host", finding{Unsafe, "uts", "host"}},
	{"userns_mode: host", finding{Unsafe, "userns_mode", "host"}},
	{"cgroup: host", finding{Unsafe, "cgroup", "host"}},
	{"cgroup_parent: system.slice", finding{Unsafe, "cgroup_parent", "system.slice"}},
	{"cap_add: [SYS_ADMIN]", finding{Unsafe, "cap_add", "SYS_ADMIN"}},
	{"cap_add: [cap_net_admin]", finding{Unsafe, "cap_add", "NET_ADMIN"}},
	{"cap_add: [ALL]", finding{Unsafe, "cap_add", "ALL"}},
	{"cap_add: [SOMETHING_NEW]", finding{Unsafe, "cap_add", "SOMETHING_NEW"}},
	{"devices: ['/dev/ttyUSB0']", finding{Unsafe, "devices", "/dev/ttyUSB0:/dev/ttyUSB0:rwm"}},
	{"device_cgroup_rules: ['c 188:* rmw']", finding{Unsafe, "device_cgroup_rules", "c 188:* rmw"}},
	{"gpus: all", finding{Unsafe, "gpus", "{count: all}"}},
	{"gpus: [{driver: nvidia, device_ids: ['1', '0']}]", finding{Unsafe, "gpus", "{device_ids: [0, 1], driver: nvidia}"}},
	{"runtime: nvidia", finding{Unsafe, "runtime", "nvidia"}},
	{"security_opt: ['seccomp:unconfined']", finding{Unsafe, "security_opt", "seccomp=unconfined"}},
	{"security_opt: ['apparmor=unconfined']", finding{Unsafe, "security_opt", "apparmor=unconfined"}},
	{"security_opt: ['label:disable']", finding{Unsafe, "security_opt", "label=disable"}},
	{"security_opt: ['label=type:custom_t']", finding{Unsafe, "security_opt", "label=type:custom_t"}},
	{"security_opt: ['systempaths=unconfined']", finding{Unsafe, "security_opt", "systempaths=unconfined"}},
	{"security_opt: ['seccomp=./profile.json']", finding{Unsafe, "security_opt", "seccomp=./profile.json"}},
	{"security_opt: ['no-new-privileges:false']", finding{Unsafe, "security_opt", "no-new-privileges=false"}},
	{"annotations: {org.systemd.property.Slice: x}", finding{Unsafe, "annotations", "org.systemd.property.Slice=x"}},
	{"sysctls: {kernel.core_pattern: x}", finding{Unsafe, "sysctls", "kernel.core_pattern=x"}},
	{"storage_opt: {other: x}", finding{Unsafe, "storage_opt", "other=x"}},
	{"logging: {driver: syslog, options: {syslog-address: 'unix:///run/x'}}", finding{Unsafe, "logging", "{driver: syslog, options: {syslog-address: unix:///run/x}}"}},
	{"logging: {options: {syslog-address: 'udp://10.0.0.1'}}", finding{Unsafe, "logging", "{options: {syslog-address: udp://10.0.0.1}}"}},
	{"volumes_from: ['container:vpn']", finding{Refused, "volumes_from", "container:vpn"}},
	{"volumes_from: ['container:marineris:ro']", finding{Refused, "volumes_from", "container:marineris:ro"}},
	{"network_mode: 'container:abad1'", finding{Refused, "network_mode", "container:abad1"}},
	{"pid: 'container:marineris'", finding{Refused, "pid", "container:marineris"}},
	{"pid: 'container:/marineris'", finding{Refused, "pid", "container:/marineris"}},
	{"pid: 'container:abad1dea0000'", finding{Refused, "pid", "container:abad1dea0000"}},
	{"pid: 'container:abad1'", finding{Refused, "pid", "container:abad1"}},
	{"ipc: 'container:marineris'", finding{Refused, "ipc", "container:marineris"}},
	{"ipc: 'container:/marineris'", finding{Refused, "ipc", "container:/marineris"}},
	{"ipc: 'container:abad1dea0000'", finding{Refused, "ipc", "container:abad1dea0000"}},
	{"ipc: 'container:abad1'", finding{Refused, "ipc", "container:abad1"}},
	{"hostname: authelia", finding{Refused, "hostname", "authelia"}},
	{"hostname: Marineris-Caddy.", finding{Refused, "hostname", "Marineris-Caddy."}},
	{"hostname: crowdsec.lan", finding{Refused, "hostname", "crowdsec.lan"}},
	{"networks: {default: {aliases: [web, authelia]}}", finding{Refused, "networks.default.aliases", "authelia"}},
	{"networks: {default: {aliases: [CrowdSec]}}", finding{Refused, "networks.default.aliases", "CrowdSec"}},
	{"hostname: auth.example.com", finding{Refused, "hostname", "auth.example.com"}},
	{"hostname: Auth.Other.org.", finding{Refused, "hostname", "Auth.Other.org."}},
	{"networks: {default: {aliases: [web, AUTH.example.com]}}", finding{Refused, "networks.default.aliases", "AUTH.example.com"}},
	{"networks: {shared: {aliases: [marineris-anything]}}", finding{Refused, "networks.shared.aliases", "marineris-anything"}},
	{"volumes: ['/srv/media:/media:rshared']", finding{Unsafe, "volumes", "/srv/media:/media:rw,rshared"}},
	{"volumes: [{type: cluster, source: v, target: /v}]", finding{Unsafe, "volumes", "cluster:v:/v:rw"}},
	{"volumes: ['/var/run/docker.sock:/var/run/docker.sock']", finding{Refused, "volumes", "/var/run/docker.sock:/var/run/docker.sock:rw"}},
	{"volumes: ['/:/host']", finding{Refused, "volumes", "/:/host:rw"}},
	{"volumes: ['/etc:/etc:ro']", finding{Refused, "volumes", "/etc:/etc:ro"}},
	{"volumes: ['/opt/other:/data']", finding{Refused, "volumes", "/opt/other:/data:rw"}},
	{"volumes: ['./../../secrets:/s']", finding{Refused, "volumes", "/opt/marineris/data/secrets:/s:rw"}},
	{"volumes: ['/opt/marineris/data:/d']", finding{Refused, "volumes", "/opt/marineris/data:/d:rw"}},
	{"volumes: ['/opt/marineris/data/authelia:/d:ro']", finding{Refused, "volumes", "/opt/marineris/data/authelia:/d:ro"}},
	{"volumes: ['/opt/marineris:/d']", finding{Refused, "volumes", "/opt/marineris:/d:rw"}},
	{"volumes: ['/srv/marineris/deploy/.env:/d']", finding{Refused, "volumes", "/srv/marineris/deploy/.env:/d:rw"}},
	{"volumes: ['/srv/marineris:/d:ro']", finding{Refused, "volumes", "/srv/marineris:/d:ro"}},
	{"volumes: ['../other:/d']", finding{Unsafe, "volumes", "/opt/marineris/data/stacks/other:/d:rw"}},
	{"volumes: [{type: bind, source: ../other/config, target: /d, read_only: true}]", finding{Unsafe, "volumes", "/opt/marineris/data/stacks/other/config:/d:ro"}},
	{"volumes: ['..:/d']", finding{Unsafe, "volumes", "/opt/marineris/data/stacks:/d:rw"}},
	{"volumes: [{type: volume, target: /v, volume: {labels: {io.marineris.system: 'true'}}}]", finding{Refused, "volumes.volume.labels", "io.marineris.system=true"}},
	{"labels: {io.marineris.system: 'true'}", finding{Refused, "labels", "io.marineris.system=true"}},
	{"use_api_socket: true", finding{Refused, "use_api_socket", "true"}},
	{"models: [m]", finding{Refused, "models", ""}},
	{"credential_spec: {registry: x}", finding{Refused, "credential_spec", "{registry: x}"}},
}

// Settings that a service alone has, and those outside the services.
var fileCases = []struct {
	yaml string
	want finding
}{
	{"services: {a: {build: .}}", finding{Refused, "build", "{context: /opt/marineris/data/stacks/s, dockerfile: Dockerfile}"}},
	{"services: {a: {image: x, container_name: marineris}}", finding{Refused, "container_name", "marineris"}},
	{"services: {a: {image: x, container_name: marineris-anything}}", finding{Refused, "container_name", "marineris-anything"}},
	{"services: {a: {image: x, container_name: Authelia}}", finding{Refused, "container_name", "Authelia"}},
	{"services: {a: {image: x, container_name: Auth.example.com}}", finding{Refused, "container_name", "Auth.example.com"}},
	{"services: {a: {image: x, container_name: crowdsec}}", finding{Refused, "container_name", "crowdsec"}},
	{"services: {a: {provider: {type: tool}}}", finding{Refused, "provider", "{type: tool}"}},
	{"services: {a: {image: x, post_start: [{command: [x]}]}}", finding{Refused, "post_start", "{command: [x]}"}},
	{"services: {a: {image: x, pre_stop: [{command: [x]}]}}", finding{Refused, "pre_stop", "{command: [x]}"}},
	{"services: {a: {image: x, deploy: {labels: {io.marineris.system: 'true'}}}}", finding{Refused, "deploy.labels", "io.marineris.system=true"}},
	{"services: {a: {image: x, deploy: {resources: {reservations: {devices: [{capabilities: [gpu], driver: nvidia, count: 1}]}}}}}", finding{Unsafe, "deploy.resources.reservations.devices", "{capabilities: [gpu], count: 1, driver: nvidia}"}},
	{"services: {a: {image: x, deploy: {resources: {reservations: {generic_resources: [{discrete_resource_spec: {kind: gpu, value: 1}}]}}}}}", finding{Unsafe, "deploy.resources.reservations.generic_resources", "{discrete_resource_spec: {kind: gpu, value: 1}}"}},
	{"services: {a: {image: x}}\nmodels: {m: {model: x}}", finding{Refused, "models", "{m: {model: x}}"}},
	{"services: {a: {image: x}}\ninclude: [other.yaml]", finding{Refused, "include", ""}},
	{"services: {a: {image: x}}\njobs: {j: {image: x}}", finding{Refused, "jobs", ""}},
	{"services: {a: {image: x, extends: {file: other.yaml, service: a}}}", finding{Refused, "extends", "other.yaml"}},
	{"services: {a: {image: x, env_file: /etc/passwd}}", finding{Refused, "env_file", "/etc/passwd"}},
	{"services: {a: {image: x, pre_start: [{command: [x], env_file: /etc/passwd}]}}", finding{Refused, "pre_start.env_file", "/etc/passwd"}},
	{"services: {a: {image: x, label_file: ../x}}", finding{Refused, "label_file", "../x"}},
	{"services: {a: {image: x}}\nsecrets: {s: {file: /etc/passwd}}", finding{Refused, "secrets.s.file", "/etc/passwd"}},
	{"services: {a: {image: x}}\nconfigs: {c: {file: ../x}}", finding{Refused, "configs.c.file", "../x"}},
	{"services: {a: {image: x}}\nsecrets: {s: {environment: A, driver: d}}", finding{Unsafe, "secrets.s.driver", "d"}},
	{"services: {a: {image: x}}\nconfigs: {c: {content: x, template_driver: d}}", finding{Unsafe, "configs.c.template_driver", "d"}},
	{"services: {a: {image: x}}\nvolumes: {v: {labels: {io.marineris.system: 'true'}}}", finding{Refused, "volumes.v.labels", "io.marineris.system=true"}},
	{"services: {a: {image: x}}\nvolumes: {v: {name: /etc}}", finding{Refused, "volumes.v.name", "/etc"}},
	{"services: {a: {image: x}}\nvolumes: {v: {driver: other}}", finding{Unsafe, "volumes.v.driver", "other"}},
	{"services: {a: {image: x}}\nvolumes: {v: {driver_opts: {type: ext4, device: /dev/sda1}}}", finding{Unsafe, "volumes.v.driver_opts", "{device: /dev/sda1, type: ext4}"}},
	{"services: {a: {image: x}}\nvolumes: {v: {driver_opts: {type: none, o: bind, device: /}}}", finding{Refused, "volumes.v.driver_opts", "{device: /, o: bind, type: none}"}},
	{"services: {a: {image: x}}\nvolumes: {v: {driver_opts: {type: tmpfs, o: 'ro,bind', device: /}}}", finding{Refused, "volumes.v.driver_opts", `{device: /, o: "ro,bind", type: tmpfs}`}},
	{volume("v: {driver_opts: {type: none, o: rbind, device: /opt/marineris/data/authelia}}"), finding{Refused, "volumes.v.driver_opts", "{device: /opt/marineris/data/authelia, o: rbind, type: none}"}},
	{volume("v: {driver: local, driver_opts: {type: none, o: bind, device: ../other}}"), finding{Unsafe, "volumes.v.driver_opts", "{device: /opt/marineris/data/stacks/other, o: bind, type: none}"}},
	{volume("v: {driver_opts: {type: none, o: 'bind,rshared', device: /srv/media}}"), finding{Unsafe, "volumes.v.driver_opts", `{device: /srv/media, o: "bind,rshared", type: none}`}},
	{volume("v: {driver_opts: {type: overlay, o: 'lowerdir=/srv/a:/srv/b', device: overlay}}"), finding{Unsafe, "volumes.v.driver_opts", "{device: overlay, o: lowerdir=/srv/a:/srv/b, type: overlay}"}},
	{volume("v: {driver_opts: {type: overlay, o: 'lowerdir=/srv/a:/opt/marineris', device: overlay}}"), finding{Refused, "volumes.v.driver_opts", "{device: overlay, o: lowerdir=/srv/a:/opt/marineris, type: overlay}"}},
	{volume("v: {driver_opts: {type: overlay, o: 'lowerdir=/srv/a:/srv/marineris/deploy', device: overlay}}"), finding{Refused, "volumes.v.driver_opts", "{device: overlay, o: lowerdir=/srv/a:/srv/marineris/deploy, type: overlay}"}},
	{volume("v: {driver_opts: {type: overlay, o: 'lowerdir=/', device: overlay}}"), finding{Refused, "volumes.v.driver_opts", "{device: overlay, o: lowerdir=/, type: overlay}"}},
	{volume("v: {driver_opts: {type: nfs, o: 'addr=10.0.0.2', device: ':/m', other: x}}"), finding{Unsafe, "volumes.v.driver_opts", "{device: :/m, o: addr=10.0.0.2, other: x, type: nfs}"}},
	// Only the password of a share is masked, wherever it is and however it is
	// written. What Docker reads as an option of its own always shows.
	{volume("v: {driver_opts: {type: cifs, device: //nas/films, o: 'username=u,password=hunter2,uid=1000,move'}}"), finding{Unsafe, "volumes.v.driver_opts", `{device: //nas/films, o: "username=u,password=********,uid=1000,move", type: cifs}`}},
	{volume("v: {driver_opts: {type: cifs, device: //nas/films, o: 'move, PASS =hunter2 ,username=u'}}"), finding{Unsafe, "volumes.v.driver_opts", `{device: //nas/films, o: "move, PASS =********,username=u", type: cifs}`}},
	{volume("v: {driver_opts: {type: cifs, device: //nas/films, o: 'pass=a=b,password2=hunter2,vers=3.0,remount'}}"), finding{Unsafe, "volumes.v.driver_opts", `{device: //nas/films, o: "pass=********,password2=********,vers=3.0,remount", type: cifs}`}},
	{volume("v: {driver_opts: {type: cifs, device: //nas/films, o: 'password=hun,,ter2,uid=1000,move'}}"), finding{Unsafe, "volumes.v.driver_opts", `{device: //nas/films, o: "password=********,uid=1000,move", type: cifs}`}},
	{volume("v: {driver_opts: {type: cifs, device: //nas/films, o: 'password=hun,ter2,t=r,noperm,move'}}"), finding{Unsafe, "volumes.v.driver_opts", `{device: //nas/films, o: "password=********,noperm,move", type: cifs}`}},
	{volume("v: {driver_opts: {type: cifs, device: //nas/films, o: 'password=x,,rshared,hunter2'}}"), finding{Unsafe, "volumes.v.driver_opts", `{device: //nas/films, o: "password=********,rshared", type: cifs}`}},
	{volume("v: {driver_opts: {type: cifs, device: /etc, o: 'password=x,,bind'}}"), finding{Refused, "volumes.v.driver_opts", `{device: /etc, o: "password=********,,bind", type: cifs}`}},
	{volume("v: {driver_opts: {type: cifs, device: //nas/films, password: hunter2}}"), finding{Unsafe, "volumes.v.driver_opts", `{device: //nas/films, password: "********", type: cifs}`}},
	{volume("v: {driver_opts: {type: ext4, device: '/dev/sda1,password=x', o: 'password=hunter2,,errors=continue'}}"), finding{Unsafe, "volumes.v.driver_opts", `{device: "/dev/sda1,password=x", o: "password=********,,errors=continue", type: ext4}`}},
	{volume("v: {driver_opts: {type: overlay, device: overlay, o: 'lowerdir=/srv/a\\,password=x:/srv/b'}}"), finding{Unsafe, "volumes.v.driver_opts", `{device: overlay, o: "lowerdir=/srv/a\\,password=x:/srv/b", type: overlay}`}},
	// Volumes of Marineris, by their final name.
	{volume("v: {external: true, name: marineris_caddy-admin}"), finding{Refused, "volumes.v.name", "marineris_caddy-admin"}},
	{volume("marineris_caddy-data: {external: true}"), finding{Refused, "volumes.marineris_caddy-data.name", "marineris_caddy-data"}},
	{volume("v: {name: marineris_crowdsec-db}"), finding{Refused, "volumes.v.name", "marineris_crowdsec-db"}},
	{volume("v: {external: true, name: by-label}"), finding{Refused, "volumes.v.name", "by-label"}},
	{"services: {a: {image: x, volumes: ['v:/v']}}\nvolumes: {v: {external: true, name: marineris_caddy-admin}}", finding{Refused, "volumes.v.name", "marineris_caddy-admin"}},
	{"services: {a: {image: x, pre_start: [{command: [x], volumes: [{type: volume, source: v, target: /v, volume: {subpath: a}}]}]}}\nvolumes: {v: {external: true, name: marineris_caddy-admin}}", finding{Refused, "volumes.v.name", "marineris_caddy-admin"}},
	// Volumes that exist are what Docker says they are.
	{volume("disk: {}"), finding{Unsafe, "volumes.disk.driver_opts", "{device: /dev/sdb1, type: ext4}"}},
	{volume("disk: {driver_opts: {type: ext4, device: /dev/sdb1}}"), finding{Unsafe, "volumes.disk.driver_opts", "{device: /dev/sdb1, type: ext4}"}},
	{volume("disk: {driver_opts: {type: nfs, o: addr=10.0.0.2, device: ':/m'}}"), finding{Unsafe, "volumes.disk.driver_opts", "{device: /dev/sdb1, type: ext4}"}},
	{volume("v: {external: true, name: s_disk}"), finding{Unsafe, "volumes.v.driver_opts", "{device: /dev/sdb1, type: ext4}"}},
	{volume("etc: {}"), finding{Refused, "volumes.etc.driver_opts", "{device: /etc, o: bind, type: none}"}},
	{volume("cloud: {external: true}"), finding{Unsafe, "volumes.cloud.driver", "rclone"}},
	{"services: {a: {image: x}}\nnetworks: {default: {labels: {io.marineris.system: 'true'}}}", finding{Refused, "networks.default.labels", "io.marineris.system=true"}},
	{"services: {a: {image: x}}\nnetworks: {default: {driver: other}}", finding{Unsafe, "networks.default.driver", "other"}},
	{"services: {a: {image: x}}\nnetworks: {default: {ipam: {driver: other}}}", finding{Unsafe, "networks.default.ipam.driver", "other"}},
	{"services: {a: {image: x}}\nnetworks: {default: {ipam: {options: {a: b}}}}", finding{Unsafe, "networks.default.ipam.options", "{a: b}"}},
	{"services: {a: {image: x}}\nnetworks: {default: {driver: macvlan, driver_opts: {parent: docker0}}}", finding{Unsafe, "networks.default.driver_opts", "parent=docker0"}},
	{"services: {a: {image: x}}\nnetworks: {default: {driver_opts: {com.docker.network.bridge.name: br0}}}", finding{Unsafe, "networks.default.driver_opts", "com.docker.network.bridge.name=br0"}},
	{"services: {a: {image: x}}\nnetworks: {default: {driver: macvlan, driver_opts: {parent: br-beefc0ffee00}}}", finding{Refused, "networks.default.driver_opts", "parent=br-beefc0ffee00"}},
}

func volume(declared string) string {
	return "services: {a: {image: x}}\nvolumes: {" + declared + "}"
}

// hooked is a stack whose pre_start hook has these mounts.
func hooked(mount string) string {
	return "services: {a: {image: x, pre_start: [{command: [x], volumes: [" + mount + "]}]}}"
}

// Compose would give Docker the name as it is written, whoever the volume
// belongs to.
func TestAHookCannotUseAVolumeTheFileDoesNotDeclare(t *testing.T) {
	for _, mount := range []string{
		"'marineris_caddy-admin:/v'",
		"{type: volume, source: marineris_caddy-admin, target: /v, volume: {subpath: a}}",
		"{type: volume, source: /etc, target: /v}",
		"'s_disk:/v'",
		"'new:/v'",
	} {
		vs := checkCompose(t, hooked(mount))
		if len(vs) != 1 || vs[0].Level != Refused || !vs[0].Partial || !strings.Contains(vs[0].Message, "undefined volume") {
			t.Errorf("%s: findings %+v", mount, vs)
		}
	}
}

// The hosts of the sign-in portal on the server of these tests.
var portalHosts = map[string]bool{"auth.example.com": true, "auth.other.org": true}

// Names no service takes, compared as DNS does.
var reservedServices = []string{"marineris", "authelia", "crowdsec", "marineris-anything", "Authelia", "crowdsec.", "authelia.lan", "auth.example.com", "Auth.Other.org"}

// Networks and models the container cases refer to.
const declared = "\nnetworks: {ui: {external: true, name: marineris_ui}, host: {external: true, name: host}, shared: {external: true}}"

// ordinaryStacks deploy without any finding, but for the refusal of a hook.
var ordinaryStacks = []string{
	`services:
  jellyfin:
    image: jellyfin/jellyfin:10.10
    container_name: jellyfin
    hostname: jellyfin
    user: "1000:1000"
    restart: unless-stopped
    init: true
    environment:
      TZ: Europe/Paris
    volumes:
      - config:/config
      - ./cache:/cache
      - /srv/media:/media:ro
    tmpfs: [/tmp]
    ports: ["8096:8096"]
    cap_drop: [ALL]
    cap_add: [CHOWN, NET_BIND_SERVICE]
    security_opt: ["no-new-privileges:true"]
    read_only: true
    networks: [default, apps]
    labels:
      io.marineris.main: "true"
    healthcheck:
      test: ["CMD", "true"]
      interval: 30s
    external_links: [other]
    logging:
      driver: json-file
      options: {max-size: 10m, max-file: "3"}
    x-note: kept
volumes:
  config: {}
networks:
  apps:
    external: true
    name: marineris-apps
x-note: {any: thing}
`,
	`services:
  caddy:
    image: caddy:2
    extra_hosts: ["host.docker.internal:host-gateway"]
    dns: [1.1.1.1]
    sysctls: {net.core.somaxconn: 1024}
    ulimits: {nofile: 65536, nproc: {soft: 10, hard: 20}}
    configs: [{source: page, target: /srv/index.html}]
    secrets: [token]
  valkey:
    image: valkey/valkey:9
    depends_on: {caddy: {condition: service_started}}
    network_mode: "service:caddy"
    pid: "service:caddy"
    ipc: private
    shm_size: 64m
    cpuset: "0,1"
    stop_grace_period: 1m
    profiles: [cache]
    deploy:
      replicas: 1
      resources: {limits: {cpus: "1", memory: 1g}}
      restart_policy: {condition: on-failure}
configs:
  page: {content: hello}
secrets:
  token: {file: ./token}
`,
	`services:
  media:
    image: x
    volumes: [nas:/nas, share:/share, scratch:/scratch]
    networks: {lan: {ipv4_address: 192.168.1.9, aliases: [media]}}
    pre_start:
      - command: [chown, "-R", "1000", /nas]
        user: root
        cap_add: [CHOWN]
        volumes: [nas:/nas]
volumes:
  nas: {driver_opts: {type: nfs, o: "addr=192.168.1.2,rw", device: ":/media"}}
  share: {driver: local, driver_opts: {type: cifs, o: "username=a,password=b", device: "//192.168.1.2/media"}}
  scratch: {driver_opts: {type: tmpfs, device: tmpfs, o: size=100m}}
networks:
  lan:
    driver: macvlan
    driver_opts: {parent: eth0.20}
    ipam: {config: [{subnet: 192.168.1.0/24, gateway: 192.168.1.1}]}
`,
	volume("media: {}, nas: {}, new: {}, vpn_data: {external: true}, v: {driver_opts: {type: none, o: 'bind,ro', device: /srv/films}}"),
	volume("own: {driver: local, driver_opts: {type: none, o: bind, device: ./data}}"),
	hooked("'vpn_data:/v', 'nas:/n', 'new:/w', ./data:/d, /srv/media:/m, /v2") + "\nvolumes: {vpn_data: {external: true}, nas: {}, new: {}}",
	"services: {caddy: {image: x, container_name: caddy, hostname: caddy}, valkey: {image: x, container_name: valkey, networks: {default: {aliases: [valkey, cache]}}}}",
	"services: {my-authelia: {image: x, container_name: marinerisk, hostname: app.marineris.example, networks: {default: {aliases: [crowdsec-ui, authelia2]}}}}",
	"services: {auth: {image: x, container_name: auth, hostname: app.example.com, networks: {default: {aliases: [auth.example.net, auth.example.com.lan, my-auth.example.com]}}}}",
	"services: {a: {image: x, develop: {watch: [{path: /src, action: sync, target: /src}]}}}",
}

type recorded struct {
	Compose string `json:"compose"`
	// Roots are the allowed bind roots when they are not the usual ones.
	Roots    []string    `json:"roots,omitempty"`
	Findings []Violation `json:"findings"`
}

func checkCompose(t *testing.T, compose string) []Violation {
	t.Helper()
	d := installation(t, "marineris", "marineris-apps")
	m := NewManager("/opt/marineris/data/stacks", "", []string{"/srv", "/mnt"}, []string{"marineris", "marineris-caddy"}, d, "marineris-apps")
	m.SetPortalHosts(func(context.Context) (map[string]bool, error) { return portalHosts, nil })
	vs, err := m.Check(context.Background(), "s", []byte(compose), nil)
	if err != nil {
		t.Fatalf("%s\n%v", compose, err)
	}
	return vs
}

// The findings are recorded for the demo, which has to report the same.
func TestStackPolicy(t *testing.T) {
	var all []recorded
	check := func(compose, service string, want finding) {
		t.Helper()
		vs := checkCompose(t, compose)
		all = append(all, recorded{Compose: compose, Findings: vs})
		vs = withoutHook(t, compose, vs)
		if len(vs) != 1 {
			t.Errorf("%s\nfindings %+v, want one", compose, vs)
			return
		}
		if got := (finding{vs[0].Level, vs[0].Setting, vs[0].Value}); got != want || vs[0].Service != service || vs[0].Message == "" {
			t.Errorf("%s\nfinding %+v, want %q %+v", compose, vs[0], service, want)
		}
	}
	for _, c := range containerCases {
		if c.want.setting == "models" {
			continue // they need a top-level section: TestModelsAreRefusedWithTheReason
		}
		check("services: {a: {image: x, "+c.yaml+"}}"+declared, "a", c.want)
		onHook := c.want
		onHook.setting = hookPrefix + onHook.setting
		check("services: {a: {image: x, pre_start: [{command: [x], "+c.yaml+"}]}}"+declared, "a", onHook)
	}
	for _, c := range fileCases {
		service := "a"
		if top, _, _ := strings.Cut(c.want.setting, "."); strings.Contains(c.yaml, "\n"+top+":") {
			service = ""
		}
		check(c.yaml, service, c.want)
	}
	for _, name := range reservedServices {
		check("services: {"+name+": {image: x}}", name, finding{Refused, "name", name})
	}
	for _, compose := range ordinaryStacks {
		vs := checkCompose(t, compose)
		all = append(all, recorded{Compose: compose, Findings: vs})
		if vs = withoutHook(t, compose, vs); len(vs) != 0 {
			t.Errorf("%s\nfindings %+v, want none", compose, vs)
		}
	}
	// Judged by the tests of docker_access_test.go.
	record := func(roots []string, compose string) {
		all = append(all, recorded{compose, roots, checkWithRoots(t, roots, compose)})
	}
	for _, c := range dockerAccess {
		record(usualRoots, c.yaml)
		record(dockerRoots, c.yaml)
	}
	for _, path := range otherSockets {
		record(dockerRoots, "services: {a: {image: x, volumes: ['"+path+":/d']}}")
		record(dockerRoots, volume("v: {driver_opts: {type: none, o: bind, device: "+path+"}}"))
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(all); err != nil {
		t.Fatal(err)
	}
	golden.Compare(t, "testdata/policy.golden.json", out.Bytes())
}

// The names a file writes are reserved, not those Compose makes from the name
// of the stack.
func TestAStackNamedAfterMarinerisDeploys(t *testing.T) {
	for _, name := range []string{"marineris-something", "authelia", "crowdsec"} {
		if got := refusals(t, manager(t), name, "services: {web: {image: x}}", ""); got != "" {
			t.Errorf("stack %s refused: %s", name, got)
		}
	}
}

// Names are judged after interpolation, and a name inherited with extends too.
func TestReservedNamesAreReadFromTheLoadedStack(t *testing.T) {
	for _, y := range []string{
		"services: {a: {image: x, hostname: '${N}'}}",
		"services: {a: {image: x, container_name: '${N}'}}",
		"services: {a: {image: x, networks: {default: {aliases: ['${N}']}}}}",
		"services: {a: {image: x}, b: {extends: {service: a}, hostname: '${N}'}}",
		"services: {a: {image: x}}\n---\nservices: {a: {hostname: '${N}'}}",
	} {
		if got := refusals(t, manager(t), "s", y, "N=authelia"); !strings.Contains(got, `"authelia"`) {
			t.Errorf("%s\nrefusals %q", y, got)
		}
	}
}

func TestModelsAreRefusedWithTheReason(t *testing.T) {
	vs := checkCompose(t, "services: {a: {image: x, models: [m]}}\nmodels: {m: {model: x}}")
	if len(vs) != 2 || vs[0].Service != "a" || vs[1].Service != "" {
		t.Fatalf("findings %+v", vs)
	}
	for _, v := range vs {
		if v.Level != Refused || v.Setting != "models" || !strings.Contains(v.Message, "cannot work here") {
			t.Errorf("finding %+v", v)
		}
	}
}

func TestAHookIsNotReportedForWhatItsServiceHas(t *testing.T) {
	vs := checkCompose(t, "services: {a: {image: x, privileged: true, cap_add: [SYS_ADMIN], pre_start: [{command: [x], cap_add: [NET_ADMIN]}]}}")
	var got []string
	for _, v := range vs {
		got = append(got, v.Setting+" "+v.Value)
	}
	slices.Sort(got)
	if want := []string{"cap_add SYS_ADMIN", "pre_start x", "pre_start.cap_add NET_ADMIN", "privileged true"}; !slices.Equal(got, want) {
		t.Fatalf("findings %q, want %q", got, want)
	}
}

// Whatever a hook does, the server cannot run it.
func TestHooksAreRefusedWithTheReason(t *testing.T) {
	for file, want := range map[string]string{
		"services: {a: {image: x, pre_start: [{command: [chown, '1000', /data]}]}}":        "chown 1000 /data",
		"services: {a: {image: x, command: [serve], pre_start: [{image: y}]}}":             "serve",
		"services: {a: {image: x, environment: {P: secret}, pre_start: [{user: '1000'}]}}": "",
	} {
		vs := checkCompose(t, file)
		if len(vs) != 1 || vs[0].Level != Refused || vs[0].Key() != (Setting{"a", "pre_start", want}) || !strings.Contains(vs[0].Message, "cannot work here") {
			t.Errorf("%s\nfindings %+v", file, vs)
		}
	}
}

// The order of the lists in the file and the syntax used do not change a value.
func TestValuesAreWrittenTheSameWay(t *testing.T) {
	values := func(fields string) string {
		var out []string
		for _, v := range checkCompose(t, "services: {a: {image: x, "+fields+"}}") {
			out = append(out, v.Setting+" "+v.Value)
		}
		slices.Sort(out)
		return strings.Join(out, "\n")
	}
	for _, same := range [][2]string{
		{"cap_add: [SYS_ADMIN, cap_bpf]", "cap_add: [CAP_BPF, sys_admin]"},
		{"devices: ['/dev/a', '/dev/b']", "devices: [{source: /dev/b, target: /dev/b, permissions: rwm}, '/dev/a:/dev/a']"},
		{"gpus: [{driver: nvidia, device_ids: [a, b]}]", "gpus: [{device_ids: [b, a], driver: nvidia}]"},
		{"security_opt: ['seccomp:unconfined']", "security_opt: ['seccomp=unconfined']"},
	} {
		if a, b := values(same[0]), values(same[1]); a != b || a == "" {
			t.Errorf("%s\n%s\n%s\n%s", same[0], a, same[1], b)
		}
	}
	if a, b := values("gpus: [{device_ids: ['a, b']}]"), values("gpus: [{device_ids: [a, b]}]"); a == b {
		t.Errorf("different values written the same way: %s", a)
	}
}

// A new version of the Compose library may bring settings: each needs a
// classification in settings.go before the update can be merged.
func TestEverySettingIsClassified(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var visit func(at string, typ reflect.Type)
	visit = func(at string, typ reflect.Type) {
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map:
			visit(at, typ.Elem())
			return
		case reflect.Struct:
		default:
			return
		}
		if seen[typ] {
			return
		}
		seen[typ] = true
		for f := range typ.Fields() {
			name, inline := yamlName(f)
			if inline && f.Type.Kind() == reflect.Struct {
				visit(at, f.Type)
			}
			if name == "" || f.Type == reflect.TypeFor[types.Extensions]() {
				continue
			}
			r, ok := settings[typ][name]
			if !ok {
				t.Errorf("%s.%s (%s of %s) has no classification in settings.go", at, name, f.Name, typ)
			} else if !r.closed {
				visit(at+"."+name, f.Type)
			}
		}
	}
	visit("compose.yaml", reflect.TypeFor[types.Project]())
	if len(seen) < 25 {
		t.Fatalf("only %d objects visited", len(seen))
	}
	for typ, known := range settings {
		if !seen[typ] {
			t.Errorf("%s is classified but not used", typ)
		}
		names := map[string]bool{}
		for f := range typ.Fields() {
			name, _ := yamlName(f)
			names[name] = true
		}
		for name := range known {
			if !names[name] {
				t.Errorf("%s has no setting %q", typ, name)
			}
		}
	}
}

func TestUnknownSettingsAreRefused(t *testing.T) {
	type object struct {
		Known      string           `yaml:"known"`
		New        bool             `yaml:"new,omitempty"`
		Unset      string           `yaml:"unset"`
		Extensions types.Extensions `yaml:"#extensions,inline,omitempty"`
	}
	c := &checker{settings: map[reflect.Type]fields{reflect.TypeFor[object](): {"known": allowed}}}
	c.enter("a", reflect.ValueOf(object{Known: "x", New: true, Extensions: types.Extensions{"x-note": 1, "other": 2}}))
	if got := fmt.Sprint(c.out); len(c.out) != 2 || c.out[0].Setting != "a.new" || c.out[1].Setting != "a.other" || c.out[0].Level != Refused || c.out[1].Level != Refused {
		t.Fatalf("findings %s", got)
	}
	vs := checkCompose(t, "services: {a: {image: x, brand_new: true}}")
	if len(vs) != 1 || vs[0].Level != Refused || !strings.Contains(vs[0].Message, "brand_new") {
		t.Fatalf("findings %+v", vs)
	}
}
