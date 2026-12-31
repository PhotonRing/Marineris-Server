// The Network shares of the static demo, read and written as the server does
// (internal/stacks/share_fields.go and nfs.go), for declarations without anchors.
import { parseYaml } from './yaml.js';

const indentOf = (line) => line.length - line.trimStart().length;
const says = (line) => !!line.trim() && !line.trim().startsWith('#');
const refused = (field, message) => Object.assign(new Error(`shares: ${message}`), { field });
const bare = (s) => s.replace(/\$\{[^{}]*\}/g, '');
const isMap = (v) => !!v && typeof v === 'object' && !Array.isArray(v);

const VERSIONS = ['3', '4', '4.0', '4.1', '4.2'];
const OTHER_MOUNTS = 'bind rbind move remount unbindable runbindable private rprivate shared rshared slave rslave'.split(' ');
const TAKEN = {
  addr: 'it is the server', ro: 'use Read-only', rw: 'use Read-only',
  ...Object.fromEntries('nfsvers vers minorversion v2 v3 v4 v4.0 v4.1 v4.2'.split(' ').map((k) => [k, 'use Version'])),
  ...Object.fromEntries('suid nosuid dev nodev'.split(' ').map((k) => [k, 'Marineris always adds nosuid and nodev'])),
};

// The lines [start, end) of each volume declared at the top level.
function declarations(lines) {
  const out = [];
  const at = lines.findIndex((l) => /^volumes:\s*(#.*)?$/.test(l));
  for (let i = at + 1; at >= 0 && i < lines.length && (!says(lines[i]) || indentOf(lines[i]) > 0); i++) {
    if (!says(lines[i])) continue;
    if (indentOf(lines[i]) === 2) out.push({ name: lines[i].trim().split(':')[0], start: i, end: i + 1 });
    else if (out.length) out.at(-1).end = i + 1;
  }
  return out;
}

function checkServer(server) {
  if (!server) return 'the name or address of the server is required';
  if (server.includes(',')) return 'the server cannot contain a comma';
  if (/^[a-z0-9]([\w.-]*[a-z0-9])?$/i.test(server) || (server !== bare(server) && /^[\w.:-]*$/.test(bare(server))) || (/^[\da-f:.]+$/i.test(server) && server.split(':').length > 2)) return '';
  return `"${server}" is not the name or address of a server (nas.example.com, 192.168.1.10): the folder has its own field`;
}

function checkOptions(options) {
  for (const option of options.split(',').filter(Boolean)) {
    const [name, ...rest] = option.split('=');
    const lower = name.toLowerCase();
    if (['password', 'password2', 'passwd', 'pass', 'credentials', 'cred'].includes(lower.trim())) return `${lower} cannot be given here: other options are not kept secret`;
    if (!/^[a-z_][\w.-]*$/i.test(name)) return 'an option is a name, or name=value: separate them with commas, without a variable in a name';
    if (TAKEN[lower]) return `${name} cannot be given here: ${TAKEN[lower]}`;
    if (OTHER_MOUNTS.includes(lower)) return `${name} cannot be used with a share`;
    const value = rest.join('=');
    if (/\s/.test(value) || bare(value).includes('${')) return `the value of ${name} cannot contain spaces, nor a variable with a comma`;
  }
  return '';
}

function check(s, was) {
  const server = checkServer(s.server);
  if (server) return refused('server', server);
  if (s.folder.includes(',')) return refused('folder', 'the exported folder cannot contain a comma');
  if (!s.folder.startsWith('/') || bare(s.folder).includes('${')) return refused('folder', `the exported folder "${s.folder}" must start with / (/volume1/films)`);
  if (!VERSIONS.includes(s.version) && (s.version || !was || was.version)) return refused('version', `unknown version of NFS "${s.version}" (4 or 3)`);
  const options = checkOptions(s.options);
  return options ? refused('options', options) : null;
}

function readNFS({ type, o, device }) {
  const s = { server: '', folder: `/${device.slice(device.indexOf(':/') + 2)}`, version: '', read_only: false, options: '' };
  let ok = device.includes(':/');
  const seen = [];
  const others = [];
  for (const option of o.split(',').filter(Boolean)) {
    const [name, ...rest] = option.split('=');
    const value = rest.join('=');
    if (name === 'addr') s.server = value;
    else if (['nfsvers', 'vers'].includes(name)) s.version = value;
    else if (option === 'ro') s.read_only = true;
    else if (!['rw', 'nosuid', 'nodev', 'nolock'].includes(option)) {
      others.push(option);
      continue;
    }
    seen.push({ vers: 'nfsvers', rw: 'ro' }[name] ?? name);
  }
  ok &&= new Set(seen).size === seen.length && !(seen.includes('nfsvers') && !s.version);
  if (!s.version && type === 'nfs4') s.version = '4';
  if (seen.includes('nolock') && s.version !== '3') others.push('nolock');
  s.options = others.join(',');
  return ok && !check(s, s) ? s : null;
}

const EMPTY = { server: '', folder: '', version: '', read_only: false, options: '' };

function readShare(lines, { name, start, end }) {
  let decl;
  try {
    decl = parseYaml(lines.slice(start, end).join('\n'))?.[name];
  } catch {
    return null; // not for the reader of the demo
  }
  const opts = isMap(decl) && isMap(decl.driver_opts) ? decl.driver_opts : {};
  const text = (k) => (['object', 'undefined'].includes(typeof opts[k]) ? '' : String(opts[k]));
  const options = { type: text('type'), o: text('o'), device: text('device') };
  const flags = options.o.split(',');
  const kind = { nfs: 'NFS', nfs4: 'NFS', cifs: 'SMB' }[options.type];
  if (!kind || flags.includes('bind') || flags.includes('rbind')) return null;
  const plain = Object.keys(opts).every((k) => k in options) && (decl.driver ?? 'local') === 'local' && Object.keys(decl).every((k) => ['driver', 'driver_opts', 'name', 'labels'].includes(k) || k.startsWith('x-'));
  const read = kind === 'NFS' && plain ? readNFS(options) : null;
  return { name, kind, ...(read ?? EMPTY), editable: !!read, start, end, raw: options };
}

const readShares = (lines) => declarations(lines).map((d) => readShare(lines, d)).filter(Boolean);

export function sharesOf(compose, services) {
  return readShares(compose.split('\n')).map(({ name, kind, server, folder, version, read_only, options, editable }) => ({
    name, kind, server, folder, version, read_only, options, editable,
    used_by: services.filter((s) => s.mounts.some((m) => m.type === 'volume' && m.source === name)).map((s) => s.name),
  }));
}

// The driver options of a share that is new (was is null) or that changed.
function write(s, was) {
  let list = was ? was.raw.o.split(',') : [];
  const from = was ?? EMPTY;
  const set = (option, ...names) => {
    const i = list.findIndex((o) => names.includes(o.split('=')[0]));
    if (i >= 0) list.splice(i, 1, ...(option ? [option] : []));
    else if (option) list.push(option);
  };
  if (s.server !== from.server) set(`addr=${s.server}`, 'addr');
  if (s.version !== from.version || (was && was.raw.type !== 'nfs' && s.version)) {
    const name = list.some((o) => o.startsWith('vers=')) ? 'vers' : 'nfsvers';
    set(s.version && `${name}=${s.version}`, name);
  }
  const [before, after] = [from.options, s.options].map((o) => o.split(',').filter(Boolean));
  if (s.options !== from.options) list = list.filter((o) => !before.includes(o));
  if (s.read_only !== from.read_only) set(s.read_only ? 'ro' : '', 'ro', 'rw');
  for (const flag of ['nosuid', 'nodev']) set(flag, flag);
  if (s.options !== from.options) list.push(...after);
  if (s.version !== from.version) {
    if (s.version === '3' && !list.includes('nolock') && !list.includes('lock')) list.push('nolock');
    else if (from.version === '3' && !after.includes('nolock')) set('', 'nolock');
  }
  const host = was && s.server === from.server ? was.raw.device.split(':/')[0] : '';
  return { type: 'nfs', o: list.join(','), device: `${host}:${s.folder}` };
}

// Gives a key of the declaration another value, quoted as it was.
function replaceValue(line, key, value) {
  return line.replace(new RegExp(`((?:^|[{,])\\s*${key}:\\s*)("(?:[^"\\\\]|\\\\.)*"|'(?:[^']|'')*'|[^\\s"'][^,}#]*?)(?=\\s*(?:[,}]|#|$))`), (all, before, old) => {
    if (old.startsWith("'")) return `${before}'${value.replaceAll("'", "''")}'`;
    return before + (old.startsWith('"') || /[,:{}#]/.test(value) ? JSON.stringify(value) : value);
  });
}

// Creates and changes shares of the file.
export function editShares(compose, sent) {
  let lines = compose.split('\n');
  const done = new Set();
  sent.forEach((asked, i) => {
    const fail = (err) => { throw Object.assign(err, { field: `shares.${i}.${err.field}` }); };
    const text = (k) => String(asked[k] ?? '').trim();
    const s = { name: text('name'), kind: asked.kind, server: text('server'), folder: text('folder'), version: asked.version ?? '', read_only: !!asked.read_only, options: text('options').split(',').map((o) => o.trim()).filter(Boolean).join(',') };
    if (done.has(s.name)) fail(refused('name', `the share "${s.name}" is given twice`));
    done.add(s.name);
    if (s.kind !== 'NFS') fail(refused('kind', `unknown kind of share "${s.kind}" (NFS)`));
    const declared = declarations(lines);
    if (asked.new) {
      if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$/.test(s.name)) fail(refused('name', `invalid volume name "${s.name}"`));
      if (declared.some((d) => d.name === s.name)) fail(refused('name', `the stack already has a volume named "${s.name}"`));
      const wrong = check(s, null);
      if (wrong) fail(wrong);
      const { o, device } = write(s, null);
      const added = [`  ${s.name}:`, '    driver: local', '    driver_opts:', '      type: nfs', `      o: ${JSON.stringify(o)}`, `      device: ${JSON.stringify(device)}`];
      if (declared.length) return void lines.splice(declared.at(-1).end, 0, ...added);
      lines = lines.filter((l) => !/^volumes:\s*(\{\s*\})?\s*$/.test(l));
      let end = lines.length;
      while (end && !lines[end - 1].trim()) end--;
      return void lines.splice(end, 0, 'volumes:', ...added);
    }
    const was = readShares(lines).find((x) => x.name === s.name);
    if (!was) fail(refused('name', `the file has no share "${s.name}"`));
    if (Object.keys(EMPTY).every((k) => s[k] === was[k])) return;
    if (!was.editable) fail(refused('name', `the share "${s.name}" can only be changed in compose.yaml`));
    const wrong = check(s, was);
    if (wrong) fail(wrong);
    for (const [key, value] of Object.entries(write(s, was))) {
      if (value !== was.raw[key]) for (let n = was.start; n < was.end; n++) lines[n] = replaceValue(lines[n], key, value);
    }
  });
  return lines.join('\n');
}
