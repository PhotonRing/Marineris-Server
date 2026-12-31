// The stack policy in the static demo: same findings as internal/stacks
// (settings.go classifies the settings, rules.go has those that depend on the
// value). policy.test.js compares both on the findings the Go tests record.
// The demo does not look for unknown settings inside nested objects.
import { parseYaml } from './yaml.js';

const DATA = '/opt/marineris/data';
const STACKS = `${DATA}/stacks`;
const LABEL = 'io.marineris.system';
const UNKNOWN = 'Marineris does not know this setting';
const NO_MODELS = "'models' cannot work here: it needs a program that is not in Marineris";
const NO_BUILD = 'building images is not allowed; use a published image';
// The one path that leads a stack to Docker.
const SOCKET = '/var/run/docker.sock';
const NO_DOCKER = 'access to Docker is not allowed on this server.';
const CONTROLS_DOCKER = 'gives access to Docker: the container will control the whole server, Marineris included';
const NO_EXEC = 'cannot work here: Marineris may not run commands in a container';
const SHARED_MOUNT = 'what the container mounts there appears on the host';
const HOST_NAMESPACE = 'shares a host namespace with the container';
const OTHER_NAMESPACE = 'joins a namespace of another container';

const isMap = (v) => !!v && typeof v === 'object' && !Array.isArray(v);
const list = (v) => (v === null || v === undefined ? [] : Array.isArray(v) ? v : [v]);
const entries = (v) => (isMap(v) ? Object.keys(v).sort().map((k) => [k, v[k]]) : []);
const text = (v) => (v === null || v === undefined ? '' : String(v));
// A map, or a list of key=value, as [key, value] pairs.
const pairs = (v) => (isMap(v) ? entries(v).map(([k, x]) => [k, text(x)]) : list(v).map((s) => { const [k, ...x] = text(s).split('='); return [k, x.join('=')]; }).sort());

// The passwords of the options of a volume, masked as in internal/stacks/share_masking.go.
const MASK = '********';
const words = (s) => new Set(s.split(/\s+/));
const PASSWORDS = words('password password2 passwd pass');
const MOUNT_FLAGS = words('defaults ro rw suid nosuid dev nodev exec noexec sync async dirsync remount mand nomand atime noatime diratime nodiratime bind rbind unbindable runbindable private rprivate shared rshared slave rslave relatime norelatime strictatime nostrictatime move');
const SMB_SWITCHES = words('user_xattr forceuid forcegid multichannel blocksend autotune lease hard soft perm delete mapposix mapchars dfs posixpaths linux posix unix case ignorecase brl handlecache forcemandatorylock forcemand setuidfromacl idsfromsid setuids dynperm intr strictsync serverino rwpidforward cifsacl acl locallease sign ignore_signature signloosely seal ac fsc mfsymlinks multiuser sloppy sharesock persistenthandles resilienthandles tcpnodelay sparse domainauto rdma modesid modefromsid rootfs compress witness nativesocket unicode nbsessinit guest _netdev auto lazytime');
const SMB_VALUES = words('user username domain dom workgroup ip addr unc source prefixpath servern netbiosname srcaddr iocharset uid gid cruid backupuid backupgid file_mode dir_mode dirmode port ver vers sec cache snapshot actimeo acregmax acdirmax closetimeo rsize wsize bsize esize rasize min_enc_offload retrans echo_interval handletimeout max_credits max_channels max_cached_dirs reparse symlink symlinkroot upcall_target cred credentials context fscontext defcontext rootcontext');
export const isPassword = (name) => PASSWORDS.has(name.trim().toLowerCase());
export const isFlag = (o) => MOUNT_FLAGS.has(o.trim());

export function isSMBOption(option) {
  const name = option.trim().toLowerCase().split('=')[0];
  return SMB_SWITCHES.has(name) || SMB_SWITCHES.has(name.replace(/^no/, '')) || (option.includes('=') && SMB_VALUES.has(name));
}

function maskList(value, smb) {
  const options = value.split(',');
  const out = [];
  for (let i = 0; i < options.length;) {
    const option = options[i++];
    const at = option.indexOf('=');
    if (at < 0 || !isPassword(option.slice(0, at)) || (!smb && i > 1 && options[i - 2].endsWith('\\'))) {
      out.push(option);
      continue;
    }
    out.push(option.slice(0, at + 1) + MASK);
    // The rest of an SMB password with commas; the flags of Docker still show.
    while (smb && i < options.length) {
      const o = options[i];
      if (isFlag(o)) out.push(o);
      else if (o === '') {
        let next = i + 1;
        while (next < options.length && isFlag(options[next])) next++;
        if (next === options.length) break;
        out.push(...options.slice(i + 1, next));
        i = next;
      } else if (isSMBOption(o) || (o.includes('=') && isPassword(o.split('=')[0]))) break;
      i++;
    }
  }
  return out.join(',');
}

export function maskOptions(options) {
  const smb = ['cifs', 'smb3'].includes(text(options.type).trim().toLowerCase());
  return Object.fromEntries(Object.entries(options).map(([k, v]) => [k, isPassword(k) ? MASK : k.trim().toLowerCase() === 'o' ? maskList(text(v), smb) : v]));
}

// Like canonical in internal/stacks/settings.go.
function canonical(v, inside = false) {
  if (Array.isArray(v)) return `[${v.map((x) => canonical(x, true)).sort().join(', ')}]`;
  if (isMap(v)) return `{${entries(v).map(([k, x]) => `${canonical(k, true)}: ${canonical(x, true)}`).join(', ')}}`;
  if (v === null) return 'null';
  return inside && !/^[\w./@=+:-]+$/.test(String(v)) ? JSON.stringify(String(v)) : String(v);
}

const clean = (path) => {
  const out = [];
  for (const part of path.split('/')) {
    if (part === '..') out.pop();
    else if (part && part !== '.') out.push(part);
  }
  return `/${out.join('/')}`;
};
const within = (path, root) => path === root || path.startsWith(`${root}/`);
const relativeInside = (p) => !!p && !/^[/~]|\$/.test(p) && !/^\.\.(\/|$)/.test(p.split('/').reduce((out, x) => (x === '..' && out.length && out.at(-1) !== '..' ? out.slice(0, -1) : x && x !== '.' ? [...out, x] : out), []).join('/'));

// Whether a path of the file, relative to the folder of the stack, is its .env.
export const isDotEnv = (p) => relativeInside(p) && clean(p) === '/.env';

const FORBIDDEN = ['/', '/etc', '/root', '/home', '/boot', '/dev', '/proc', '/sys', '/run', '/var/run', '/var/lib/docker', '/var/lib/containerd', '/usr', '/bin', '/sbin', '/lib', '/lib64'];

function mountOf(v, dir) {
  let m = v;
  if (!isMap(v)) {
    const [source, target, options = ''] = text(v).includes(':') ? text(v).split(':') : ['', text(v)];
    const opts = options.split(',');
    m = { type: /^[/.~]/.test(source) ? 'bind' : 'volume', source, target, read_only: opts.includes('ro'), bind: { propagation: opts.find((o) => /^r?(shared|slave|private)$/.test(o)) } };
  }
  const source = m.type === 'bind' ? (text(m.source).startsWith('/') ? m.source : clean(`${dir}/${m.source}`)) : text(m.source);
  const propagation = m.bind?.propagation;
  return { ...m, source, propagation, value: `${source}:${text(m.target)}:${[m.read_only ? 'ro' : 'rw', propagation].filter(Boolean).join(',')}` };
}

// A folder or file of Marineris, inside one, or holding one.
const reachesOwnPath = (path, { ownPaths = [] }) => path === '/' || [DATA, ...ownPaths].some((own) => within(path, own) || within(own, path));

// The Owner can accept access to Docker once the server allows it.
function judgeDockerAccess({ roots }) {
  if (roots.includes(SOCKET)) return ['unsafe', CONTROLS_DOCKER];
  const line = [...roots.filter((r) => r !== STACKS), SOCKET].join(',');
  return ['refused', `${NO_DOCKER} To let the Owner accept it, put this line in Marineris's .env: MARINERIS_ALLOWED_BIND_ROOTS=${line} and run 'docker compose up -d' again`];
}

// The level and message of a folder of the host, nothing when it is allowed.
function judgeBind(path, ctx) {
  if (!path.startsWith('/')) return ['refused', `bind mount "${path}" is not an absolute path`];
  const source = clean(path);
  if (FORBIDDEN.includes(source)) return ['refused', `bind mount of ${source} is never allowed`];
  if (source.endsWith('docker.sock') || source.includes('/docker.sock')) {
    if (path !== SOCKET) return ['refused', `the Docker socket is only accepted under its usual path: write ${SOCKET} instead of ${path}`];
    return judgeDockerAccess(ctx);
  }
  if (within(source, ctx.dir)) return undefined;
  if (within(source, STACKS)) return ['unsafe', `bind mount ${source} gives access to the folders of other stacks`];
  if (reachesOwnPath(source, ctx)) return ['refused', `bind mount ${source} reaches the files of Marineris itself`];
  if (ctx.roots.some((root) => within(source, root))) return undefined;
  return ['refused', `bind mount ${source} is outside the stack directory and the allowed roots (${ctx.roots.join(', ')})`];
}

// Why no stack uses the volume of this name, if so.
function refusedVolume(name, { volumes }) {
  if (name && !/^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/.test(name)) return `"${name}" is not a volume name`;
  // As in internal/stacks/names.go: a later version could create it.
  const existing = volumes.find((v) => v.name === name);
  return (existing ? existing.system : /^marineris_[^_]*$/.test(name)) ? `the volume "${name}" is reserved for Marineris itself` : '';
}

function volumeDriver(v, add) {
  if (v && v !== 'local') add('unsafe', text(v), 'volume driver that Marineris does not know');
}

function volumeOptions(v, add, ctx) {
  if (!pairs(v).length) return;
  const flags = text(v.o).split(',');
  const trimmed = flags.map((f) => f.trim());
  const bound = flags.some((f) => ['bind', 'rbind'].includes(f));
  let found;
  if (!(bound || ['nfs', 'nfs4', 'cifs', 'tmpfs'].includes(v.type))
    || Object.keys(v).some((k) => !['type', 'o', 'device'].includes(k))
    || trimmed.some((f, i) => ['move', 'remount'].includes(f) || (['bind', 'rbind'].includes(f) && f !== flags[i]))) {
    found = ['unsafe', 'volume that can hold a disk or a folder of the host'];
  } else if (trimmed.some((f) => ['shared', 'rshared'].includes(f))) found = ['unsafe', SHARED_MOUNT];
  if (bound) found = judgeBind(text(v.device), ctx) || found;
  else if (found && [...text(v.o).split(/[,=:]/), text(v.device)].some((p) => p.startsWith('/') && !within(clean(p), STACKS) && reachesOwnPath(clean(p), ctx))) {
    found = ['refused', 'volume that reaches the files of Marineris itself'];
  }
  if (found) add(found[0], canonical(maskOptions(v)), found[1]);
}

// A volume that exists is what Docker says it is, whatever the file says.
function existingVolume(name, add, ctx) {
  const v = ctx.volumes.find((x) => x.name === name);
  if (!v) return;
  const at = (more) => (level, value, why) => add(level, value, `the volume "${name}" already exists: ${why}`, more);
  volumeDriver(v.driver, at('.driver'));
  volumeOptions(v.options, at('.driver_opts'), ctx);
}

const HARMLESS_CAPS = 'AUDIT_WRITE BLOCK_SUSPEND CHOWN FOWNER FSETID IPC_LOCK IPC_OWNER KILL LEASE LINUX_IMMUTABLE MKNOD NET_BIND_SERVICE NET_BROADCAST NET_RAW SETFCAP SETGID SETPCAP SETUID SYS_CHROOT SYS_NICE SYS_PACCT SYS_RESOURCE SYS_TTY_CONFIG WAKE_ALARM'.split(' ');
const PROTECTIVE = ['no-new-privileges', 'no-new-privileges=true', 'apparmor=docker-default', 'seccomp=builtin'];
const LOG_DRIVERS = ['', 'json-file', 'local', 'journald', 'none'];
const LOG_OPTIONS = ['max-size', 'max-file', 'compress', 'labels', 'labels-regex', 'env', 'env-regex', 'tag', 'mode', 'max-buffer-size'];
const NETWORK_DRIVERS = ['default', 'bridge', 'macvlan', 'ipvlan', 'overlay', 'none', 'null'];
const NETWORK_OPTIONS = [
  'com.docker.network.driver.mtu', 'com.docker.network.container_iface_prefix',
  ...['enable_icc', 'enable_ip_masquerade', 'gateway_mode_ipv4', 'gateway_mode_ipv6', 'host_binding_ipv4', 'inhibit_ipv4'].map((o) => `com.docker.network.bridge.${o}`),
  'macvlan_mode', 'ipvlan_mode', 'ipvlan_flag',
];

// A rule gets the value, the function that reports a finding of its setting
// (level, value, message, rest of the setting's name) and the context.
const allowed = () => {};
const always = (level, why) => (v, add) => { for (const x of list(v)) add(level, canonical(x), why); };
const refused = (why) => always('refused', why);
const unsafe = (why) => always('unsafe', why);
const options = (why, harmless) => (v, add) => { for (const [k, x] of pairs(v)) if (!harmless(k, x)) add('unsafe', `${k}=${x}`, why); };
// The container of Marineris that container:<name or ID> leads to.
const ownContainer = (mode, containers) => {
  if (!mode.startsWith('container:')) return undefined;
  const ref = mode.slice(10).replace(/^\//, '');
  const exact = containers.filter((c) => c.name === ref || c.id === ref);
  return (exact.length ? exact : containers.filter((c) => ref && c.id.startsWith(ref))).find((c) => c.system);
};
const namespace = (...own) => (v, add, { containers }) => {
  const mode = text(v);
  const marineris = ownContainer(mode, containers);
  if (marineris) return add('refused', mode, `a namespace of the container ${marineris.name}, reserved for Marineris itself`);
  if (own.includes(mode) || mode.startsWith('service:')) return;
  add('unsafe', mode, mode === 'host' ? HOST_NAMESPACE : mode.startsWith('container:') ? OTHER_NAMESPACE : 'namespace that Marineris does not know');
};
// Names of Marineris's own containers, by the first label, and the hosts of the
// sign-in portal, compared as DNS does.
const names = (v, add, { portalHosts }) => {
  for (const name of list(v).map(text)) {
    if (portalHosts.includes(name.toLowerCase().replace(/\.+$/, ''))) add('refused', name, `the name "${name}" is reserved for the sign-in portal`);
    else if (/^(marineris|authelia|crowdsec|marineris-[^.]*)(\.|$)/i.test(name)) add('refused', name, `the name "${name}" is reserved for Marineris itself`);
  }
};
const labels = (v, add) => { for (const [k, x] of pairs(v)) if (k === LABEL) add('refused', `${k}=${x}`, `the ${LABEL} label is reserved for Marineris itself`); };
const deviceRequest = (d) => (d === 'all' ? { count: 'all' } : Object.fromEntries(Object.entries(d).map(([k, v]) => [k, k === 'count' && v === '-1' ? 'all' : v])));
const devices = (why) => (v, add) => { for (const d of list(v)) add('unsafe', canonical(deviceRequest(d)), why); };

function network(ref, add, { networks, containers }) {
  const useApps = ' is reserved for Marineris itself; to publish a service with a route, use the apps network (marineris-apps)';
  if (ref.startsWith('container:')) {
    const own = ownContainer(ref, containers);
    if (own) add('refused', ref, `the network of the container ${own.name}${useApps}`);
    else add('unsafe', ref, OTHER_NAMESPACE);
  } else if (networks.some((n) => n.system && n.name === ref && ref !== 'marineris-apps')) add('refused', ref, `network "${ref}"${useApps}`);
  else if (ref === 'host') add('unsafe', ref, HOST_NAMESPACE);
}

const allowAll = (names) => Object.fromEntries(names.split(' ').map((n) => [n, allowed]));

// The settings a service and its pre_start hooks share.
const CONTAINER = {
  ...allowAll('blkio_config cap_drop cpu_count cpu_percent cpu_period cpu_quota cpu_rt_period cpu_rt_runtime cpus cpuset cpu_shares command configs dns dns_opt dns_search domainname entrypoint environment env_file extra_hosts group_add image init isolation label_file mem_limit mem_reservation memswap_limit mem_swappiness mac_address oom_kill_disable oom_score_adj pids_limit platform pull_policy pull_refresh_after read_only secrets shm_size stop_grace_period stop_signal tmpfs ulimits umask user working_dir'),
  annotations: options('annotation that can change how the container is run', (k) => k.startsWith('org.opencontainers.image.')),
  cap_add: (v, add) => {
    for (const c of list(v)) {
      const name = text(c).toUpperCase().replace(/^CAP_/, '');
      if (!HARMLESS_CAPS.includes(name)) add('unsafe', name, `capability ${name} grants control over the host`);
    }
  },
  cgroup_parent: unsafe("puts the container in a control group of the host, outside Docker's limits"),
  cgroup: namespace('private'),
  credential_spec: refused("'credential_spec' cannot work here: it only exists on Windows"),
  device_cgroup_rules: unsafe('gives access to devices of the host'),
  devices: (v, add) => {
    for (const d of list(v)) {
      const [source, target, permissions] = isMap(d) ? [d.source, d.target, d.permissions] : text(d).split(':');
      add('unsafe', `${source}:${target || source}:${permissions || 'rwm'}`, 'direct access to host devices');
    }
  },
  hostname: names,
  gpus: devices('gives access to the graphics cards of the host'),
  ipc: namespace('none', 'private', 'shareable'),
  labels,
  logging: (v, add) => {
    if (!LOG_DRIVERS.includes(text(v?.driver)) || pairs(v?.options).some(([k]) => !LOG_OPTIONS.includes(k))) add('unsafe', canonical(v), 'logging that makes Docker open files or connections on the host');
  },
  models: refused(NO_MODELS),
  network_mode: (v, add, ctx) => network(text(v), add, ctx),
  networks: (v, add, ctx) => {
    for (const key of isMap(v) ? Object.keys(v).sort() : list(v).map(text).sort()) {
      network(ctx.networkName(key), add, ctx);
      options('network option that Marineris does not know', (k) => /^com\.docker\.network\.endpoint\.(sysctls|ifname)$/.test(k))(v[key]?.driver_opts, (level, value, why) => add(level, value, why, `.${key}.driver_opts`));
      names(v[key]?.aliases, (level, value, why) => add(level, value, why, `.${key}.aliases`), ctx);
    }
  },
  pid: namespace(),
  privileged: (v, add) => { if (v !== false && v !== null) add('unsafe', text(v), 'privileged mode gives the container full control of the host'); },
  runtime: (v, add) => { if (v && v !== 'runc') add('unsafe', text(v), `custom runtime "${v}"`); },
  security_opt: (v, add) => {
    for (const o of list(v)) {
      const option = text(o).replace(/[=:]/, '=');
      if (!PROTECTIVE.includes(option)) add('unsafe', option, 'security option that can disable a protection');
    }
  },
  storage_opt: options('storage option that Marineris does not know', (k) => k === 'size'),
  sysctls: options('kernel setting that can change the whole host', (k) => /^(net\.|fs\.mqueue\.|kernel\.(msg|shm)|kernel\.(sem|domainname)$)/.test(k)),
  use_api_socket: (v, add, ctx) => { if (v) { const [level, why] = judgeDockerAccess(ctx); add(level, text(v), why); } },
  userns_mode: namespace(),
  uts: namespace(),
  volumes: (v, add, ctx) => {
    for (const m of list(v).map((x) => mountOf(x, ctx.dir))) {
      if (m.type === 'bind') {
        const found = judgeBind(m.source, ctx);
        if (found) add(found[0], m.value, found[1]);
        else if (/shared$/.test(text(m.propagation))) add('unsafe', m.value, SHARED_MOUNT);
      } else if (m.type === 'volume') {
        // A hook may use a volume that the file does not declare.
        if (m.source && !ctx.declares(m.source)) {
          const why = refusedVolume(m.source, ctx);
          if (why) add('refused', m.value, why);
          else {
            ctx.lockedVolume(m.source, (level, value, message) => add(level, value, message, `.${m.source}`));
            existingVolume(m.source, (level, value, message, more) => add(level, value, message, `.${m.source}${more}`), ctx);
          }
        }
      } else if (!['tmpfs', 'image'].includes(m.type)) add('unsafe', `${m.type}:${m.value}`, 'type of mount that Marineris does not know');
      labels(m.volume?.labels, (level, value, why) => add(level, value, why, '.volume.labels'));
    }
  },
  volumes_from: refused('volumes_from gives the data of another container; mount the volumes by name instead'),
};

const SERVICE = {
  ...CONTAINER,
  ...allowAll('profiles develop restart scale attach extends external_links links depends_on expose healthcheck ports stdin_open tty'),
  container_name: names,
  deploy: (v, add) => {
    labels(v?.labels, (level, value, why) => add(level, value, why, '.labels'));
    for (const part of ['limits', 'reservations']) {
      const r = v?.resources?.[part];
      const at = (name) => (level, value, why) => add(level, value, why, `.resources.${part}.${name}`);
      devices('gives access to graphics cards or other devices of the host')(r?.devices, at('devices'));
      unsafe('reserves devices of the host')(r?.generic_resources, at('generic_resources'));
    }
  },
  provider: refused("'provider' cannot work here: it needs a program that is not in Marineris"),
  // By the command: what is in a hook is judged all the same.
  pre_start: (v, add) => {
    for (const h of list(v)) add('refused', list(h?.command).join(' '), "'pre_start' cannot work here: Compose shares the volumes of the service with the hook, which the socket proxy always refuses");
  },
  post_start: refused(`'post_start' ${NO_EXEC}`),
  pre_stop: refused(`'pre_stop' ${NO_EXEC}`),
  build: (v, add, { dir }) => add('refused', canonical({ dockerfile: 'Dockerfile', ...(isMap(v) ? v : {}), context: clean(`${dir}/${isMap(v) ? v.context || '.' : v}`) }), NO_BUILD),
};

const HOOK = { ...CONTAINER, per_replica: allowed };

const NETWORK = {
  ...allowAll('name external internal attachable enable_ipv4 enable_ipv6'),
  driver: (v, add) => { if (v && !NETWORK_DRIVERS.includes(v)) add('unsafe', text(v), 'network driver that gives access to the host or that Marineris does not know'); },
  driver_opts: (v, add, { networks }) => {
    for (const [k, x] of pairs(v)) {
      const isInterface = ['parent', 'com.docker.network.bridge.name'].includes(k);
      const own = isInterface && /^br-./.test(x) && networks.find((n) => n.system && n.name !== 'marineris-apps' && n.id.startsWith(x.slice(3)));
      if (own) add('refused', `${k}=${x}`, `network "${own.name}" is reserved for Marineris itself`);
      else if (!NETWORK_OPTIONS.includes(k) && !(k === 'parent' && /^(eth|en|wl|bond)[a-z0-9]*(\.[0-9]+)?$/.test(x))) add('unsafe', `${k}=${x}`, 'option that can connect the network to an interface of the host');
    }
  },
  ipam: (v, add) => {
    if (v?.driver && v.driver !== 'default') add('unsafe', text(v.driver), 'address driver that Marineris does not know', '.driver');
    if (pairs(v?.options).length) add('unsafe', canonical(v.options), 'option of an address driver that Marineris does not know', '.options');
  },
  labels,
};

const VOLUME = {
  external: allowed,
  name: (v, add, ctx) => { const why = refusedVolume(text(v), ctx); if (why) add('refused', text(v), why); },
  driver: volumeDriver,
  driver_opts: volumeOptions,
  labels,
};

const FILE = {
  ...allowAll('name file environment content external'),
  labels,
  driver: unsafe('driver that Marineris does not know'),
  driver_opts: (v, add) => add('unsafe', canonical(v), 'option of a driver that Marineris does not know'),
  template_driver: unsafe('driver that Marineris does not know'),
};

const SECTIONS = { networks: NETWORK, volumes: VOLUME, secrets: FILE, configs: FILE };

// Like PreScan: what the server refuses before it loads the file.
function preScan(doc) {
  const out = [];
  const refuse = (service, setting, value, message) => out.push({ ...(service ? { service } : {}), setting, value, message, level: 'refused' });
  for (const k of Object.keys(doc).sort()) {
    if (k === 'include') refuse('', k, '', "'include' is not supported: put everything in one compose file");
    else if (!k.startsWith('x-') && !['services', 'name', 'version', 'models', ...Object.keys(SECTIONS)].includes(k)) refuse('', k, '', `unknown top-level key "${k}"`);
  }
  for (const [name, s] of entries(doc.services)) {
    if (s?.extends?.file !== undefined) refuse(name, 'extends', text(s.extends.file), "'extends' from another file is not supported");
    for (const [prefix, spec] of [['', s], ...list(s?.pre_start).map((h) => ['pre_start.', h])]) {
      for (const key of ['env_file', 'label_file']) {
        for (const f of list(spec?.[key])) {
          const path = text(isMap(f) ? f.path : f);
          if (!relativeInside(path)) refuse(name, prefix + key, path, `${key} "${path}" must be a relative path inside the stack directory`);
        }
      }
    }
  }
  for (const section of ['secrets', 'configs']) {
    for (const [name, e] of entries(doc[section])) {
      if (typeof e?.file === 'string' && !relativeInside(e.file)) refuse('', `${section}.${name}.file`, e.file, `${section} "${name}": file must be a relative path inside the stack directory`);
    }
  }
  if (!entries(doc.services).length) refuse('', '', '', 'the compose file defines no services');
  return out;
}

// ${VAR}, ${VAR:-default} and $VAR, from the stack's .env.
function interpolate(v, env) {
  if (typeof v === 'string') return v.replace(/\$(?:(\$)|\{(\w+)(?:(:?-)([^}]*))?\}|(\w+))/g, (_, dollar, name, op, fallback, short) => dollar || (op === ':-' ? env[name] || fallback : env[name ?? short] ?? fallback ?? ''));
  if (Array.isArray(v)) return v.map((x) => interpolate(x, env));
  return isMap(v) ? Object.fromEntries(Object.entries(v).map(([k, x]) => [k, interpolate(x, env)])) : v;
}

export function readEnv(env) {
  return Object.fromEntries(env.split('\n').map((l) => l.trim().match(/^(?:export\s+)?(\w+)\s*=\s*(.*)$/)).filter(Boolean).map(([, k, v]) => [k, v.replace(/^(["'])(.*)\1$/, '$2')]));
}

// The document of a compose file, after interpolation, or the findings that
// prevent reading it.
function load(compose, env) {
  let doc;
  try {
    doc = parseYaml(compose);
  } catch (err) {
    return { findings: [{ setting: '', value: '', message: err.message, level: 'refused' }] };
  }
  if (!isMap(doc)) return { findings: [{ setting: '', value: '', message: 'the compose file is empty', level: 'refused' }] };
  const findings = preScan(doc);
  return findings.length ? { findings } : { doc: interpolate(doc, readEnv(env)) };
}

const nameIn = (doc, stack, section, key) => text(doc[section]?.[key]?.name) || (doc[section]?.[key]?.external ? key : `${stack}_${key}`);

// The image of each service, after interpolation: none when it cannot be read.
export const imagesOf = (compose, env = '') => entries(load(compose, env).doc?.services).map(([service, s]) => ({ service, image: text(s?.image) }));

export const isReadable = (compose, env = '') => !load(compose, env).findings;

// The volumes a stack declares.
export function volumesOf({ name, compose, env = '' }) {
  const { doc } = load(compose, env);
  return entries(doc?.volumes).map(([key, v]) => ({ key, name: nameIn(doc, name, 'volumes', key), stack: name, external: v?.external, driver: text(v?.driver), options: Object.fromEntries(entries(v?.driver_opts).map(([k, x]) => [k, text(x)])) }));
}

// The volumes of a locked stack, as in internal/stacks/locked.go.
export function lockedVolumes({ acceptances, ...stack }) {
  return volumesOf(stack)
    .filter((v) => !v.external && !acceptances.some((a) => !a.service && a.setting === `volumes.${v.key}.name` && a.value === v.name));
}

// The findings of a stack. networks, containers and volumes are those of the
// server, ownPaths the files of Marineris besides its data folder, locked the
// volumes of the other stacks that are locked, owned those Docker has of the
// others, by the name of their stack.
export function checkStack(stack) {
  return findingsOf(stack).map((f) => (f.message.endsWith(CONTROLS_DOCKER) || f.message.includes(NO_DOCKER) ? { ...f, docker_access: true } : f));
}

function findingsOf({ name, compose, env = '', roots, networks, containers, volumes, ownPaths, portalHosts = [], locked = [], owned = [] }) {
  const { doc, findings: unread } = load(compose, env);
  if (unread) return unread;
  const lockedVolume = (volume, add) => {
    const v = locked.find((x) => x.name === volume);
    if (v) add('unsafe', volume, `the volume "${volume}" belongs to the stack "${v.stack}", whose unsafe settings the Owner accepted`);
  };
  const ctx = {
    dir: `${STACKS}/${name}`, roots, networks, containers, volumes, ownPaths, portalHosts, lockedVolume,
    networkName: (key) => nameIn(doc, name, 'networks', key),
    declares: (volume) => Object.hasOwn(doc.volumes || {}, volume),
  };
  // Applies the rules of an object to each setting it holds.
  const apply = (rules, object, prefix, service) => {
    const out = [];
    for (const [k, v] of entries(object)) {
      if (k.startsWith('x-') || v === null) continue;
      const add = (level, value, message, more = '') => out.push({ ...(service ? { service } : {}), setting: prefix + k + more, value, message, level });
      if (Object.hasOwn(rules, k)) rules[k](v, add, ctx);
      else add('refused', canonical(v), UNKNOWN);
    }
    return out;
  };
  const out = [];
  for (const [service, s] of entries(doc.services)) {
    if (!s?.image && !s?.build && !s?.provider && !s?.extends) out.push({ service, setting: '', value: '', message: `service "${service}" has neither an image nor a build context specified: invalid compose project`, level: 'refused' });
    names(service, (level, value, message) => out.push({ service, setting: 'name', value, message, level }), ctx);
    // A hook without a command has the one of its service.
    const own = apply(SERVICE, s?.pre_start ? { ...s, pre_start: list(s.pre_start).map((h) => ({ command: s.command, ...h })) } : s, '', service);
    // A hook has the settings of its service: they are reported once.
    const hooks = list(s?.pre_start).flatMap((h) => apply(HOOK, h, 'pre_start.', service));
    out.push(...own, ...hooks.filter((h) => !own.some((o) => `pre_start.${o.setting}` === h.setting && o.value === h.value)));
    // Compose connects any other service to the default network.
    if (!s?.networks && !s?.network_mode && doc.networks?.default) out.push(...apply(SERVICE, { networks: ['default'] }, '', service));
  }
  for (const [section, rules] of Object.entries(SECTIONS)) {
    for (const [key, declared] of entries(doc[section])) {
      if (section !== 'volumes') {
        out.push(...apply(rules, declared, `${section}.${key}.`));
        continue;
      }
      // Every volume has a name, and Compose completes the path of a folder.
      const volume = { ...declared, name: nameIn(doc, name, 'volumes', key) };
      const o = volume.driver_opts;
      if (volume.driver === 'local' && o?.o === 'bind' && o.device && !text(o.device).startsWith('/')) volume.driver_opts = { ...o, device: clean(`${ctx.dir}/${o.device}`) };
      const found = apply(rules, volume, `volumes.${key}.`);
      if (!refusedVolume(volume.name, ctx)) {
        lockedVolume(volume.name, (level, value, message) => found.push({ setting: `volumes.${key}.name`, value, message, level }));
        const other = !declared?.external && volume.name === `${name}_${key}` && !locked.some((x) => x.name === volume.name) && owned.find((x) => x.name === volume.name);
        if (other) found.push({ setting: `volumes.${key}.name`, value: volume.name, message: `the volume "${volume.name}" holds the data of the stack "${other.stack}": call this one something else, or declare it with 'external: true' and 'name: ${volume.name}' to share it`, level: 'refused' });
        existingVolume(volume.name, (level, value, message, more) => {
          const setting = `volumes.${key}${more}`;
          if (!found.some((f) => f.setting === setting && f.value === value)) found.push({ setting, value, message, level });
        }, ctx);
      }
      out.push(...found);
    }
  }
  if (doc.models) out.push({ setting: 'models', value: canonical(doc.models), message: NO_MODELS, level: 'refused' });
  return out;
}
