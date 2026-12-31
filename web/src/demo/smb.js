// The SMB shares of the static demo, and their password in .env, as the server has
// them (internal/stacks/smb.go and env_file.go).
import { isDotEnv, isFlag, isPassword, isSMBOption } from './policy.js';
import { bare, checkOptions, checkServer, isIPv6, refused, setCommon, setOption, takenBy } from './sharechecks.js';
import { parseYaml } from './yaml.js';

const TAKEN = takenBy({ 'addr ip unc source': 'it is the server', 'username user': 'it is the user', 'uid gid': 'it has its own field', sep: 'options are separated by commas' });
const nameOf = (option) => option.split('=')[0];

// The name of the variable a password is; empty when it is written in the file.
export function variableOf(password) {
  const m = /^\$(?:\{([a-z_]\w*)(?::?\?[^{}]*)?\}|([a-z_]\w*))$/i.exec(password);
  return m ? (m[1] ?? m[2]) : '';
}

// The options, each password in one piece; null when one does not end where it
// seems to.
function optionsOf(o) {
  const options = o.split(',');
  const out = [];
  for (let i = 0; i < options.length;) {
    let option = options[i++];
    if (!option) continue;
    if (option.includes('=') && isPassword(nameOf(option))) {
      while (options[i] === '' && i + 1 < options.length && !isFlag(options[i + 1])) {
        option += `,,${options[i + 1]}`;
        i += 2;
      }
      // The flags of Docker that follow are options, unless the password goes on after them.
      let j = i;
      const skipFlags = () => { while (j < options.length && isFlag(options[j])) j++; };
      skipFlags();
      const next = options[j];
      if (next === '') {
        j++;
        skipFlags();
        if (j < options.length) return null;
      } else if (next && !isSMBOption(next) && !(next.includes('=') && isPassword(nameOf(next)))) return null;
    }
    out.push(option);
  }
  return out;
}

const FIELDS = { username: 'user', user: 'user', password: 'password', pass: 'password', uid: 'uid', gid: 'gid' };

// The fields of a share, its password as the file has it; null when they cannot say
// all of it.
export function readSMB({ o, device }) {
  const [, host, folder] = /^\/\/([^/]*)\/(.*)$/s.exec(device) ?? [];
  const list = optionsOf(o);
  if (!list || host === undefined) return null;
  const address = host.replace(/^\[|\]$/g, '');
  const s = { server: isIPv6(address) ? address : host, folder, version: '', user: '', password: '', uid: '', gid: '', read_only: false, options: '' };
  let ok = !isIPv6(address) || (host.startsWith('[') && list.some((x) => ['addr', 'ip'].includes(nameOf(x))));
  const seen = [];
  const others = [];
  for (const option of list) {
    const name = nameOf(option);
    const value = option.slice(name.length + 1);
    if (['addr', 'ip'].includes(name)) ok &&= value === s.server;
    else if (FIELDS[name]) {
      s[FIELDS[name]] = value;
      ok &&= !!value || FIELDS[name] === 'password';
    } else if (option === 'ro') s.read_only = true;
    else if (!['rw', 'nosuid', 'nodev'].includes(option)) {
      others.push(option);
      continue;
    }
    seen.push(FIELDS[name] ?? { ip: 'addr', rw: 'ro' }[name] ?? name);
  }
  s.options = others.join(',');
  return ok && new Set(seen).size === seen.length && !checkSMB({ ...s, password: '' }, s) ? s : null;
}

function checkText(value) {
  if (value.includes(',')) return 'cannot contain a comma';
  if (bare(value).replaceAll('$$', '').includes('$')) return 'cannot contain a single $: write $$ for one';
  return '';
}

const isID = (value) => (/^(\$\{[^{},]*\})+$/.test(value) || (/^\d{1,10}$/.test(value) && Number(value) < 4294967295));

// s.password is a new one, or empty; was is what the file has, null for a new share.
export function checkSMB(s, was) {
  const server = checkServer(s.server);
  if (server) return refused('server', server);
  const folder = checkText(s.folder);
  if (folder) return refused('folder', `the share ${folder}`);
  if (!s.folder || s.folder.startsWith('/') || s.folder.includes('\\')) return refused('folder', 'the name of the share is required, without the server, and with "/" before a folder of it (films, films/series)');
  if (/[%?]/.test(bare(s.folder))) return refused('folder', 'the share cannot contain % or ?: Docker reads it as an address');
  const guest = s.options.split(',').includes('guest');
  const user = checkText(s.user);
  if (user) return refused('user', `the user ${user}`);
  if (!s.user && !guest && (!was || was.user)) return refused('user', 'the user is required');
  if (/[\x00-\x1f\x7f]/.test(s.password)) return refused('password', 'the password cannot contain a new line, nor another invisible character than a space');
  if (s.password.split(',').slice(1).some((x) => isFlag(x) || x.startsWith('addr='))) return refused('password', 'Docker takes a word that follows a comma of this password for an option, and the server would get another password: choose one without a comma');
  if (!s.password && !guest && !was) return refused('password', 'the password is required');
  for (const [field, name] of [['uid', 'UID'], ['gid', 'GID']]) {
    if (!s[field] && (!was || was[field])) return refused(field, `the ${name} of the files is required: the one the app runs with, often given by its variable P${name}`);
    if (s[field] && !isID(s[field])) return refused(field, `the ${name} is a number, not "${s[field]}"`);
  }
  const options = checkOptions(s.options, TAKEN);
  return options ? refused('options', options) : null;
}

// The driver options of a share that is new (was is null) or that changed. password:
// what the file says of it, empty to leave it.
export function writeSMB(s, was, password) {
  const from = was ?? { server: '', folder: '', user: '', uid: '', gid: '', read_only: false, options: '' };
  const list = was ? optionsOf(was.raw.o) : [];
  const set = (value, ...names) => {
    const name = nameOf(list.find((o) => names.includes(nameOf(o))) ?? names[0]);
    setOption(list, value && `${name}=${value}`, name);
  };
  if (s.server !== from.server && (isIPv6(s.server) || list.some((o) => ['addr', 'ip'].includes(nameOf(o))))) set(s.server, 'addr', 'ip');
  if (s.user !== from.user) set(s.user, 'username', 'user');
  if (password) set(password, 'password', 'pass');
  if (s.uid !== from.uid) set(s.uid, 'uid');
  if (s.gid !== from.gid) set(s.gid, 'gid');
  const device = was && s.server === from.server && s.folder === from.folder ? was.raw.device : `//${isIPv6(s.server) ? `[${s.server}]` : s.server}/${s.folder}`;
  return { type: 'cifs', o: setCommon(list, s, from).join(','), device };
}

// The services that receive every variable of .env, by "env_file" or "label_file":
// their own, that of a pre_start hook, or that of a service they extend.
export function envFileReaders(compose) {
  let services;
  try {
    services = parseYaml(compose)?.services ?? {};
  } catch {
    return []; // not for the reader of the demo
  }
  const reads = (spec) => [spec?.env_file, spec?.label_file].flat().some((f) => isDotEnv(String(f?.path ?? f ?? '')));
  const receives = (name, seen = []) => {
    const service = services[name];
    if (!service || seen.includes(name)) return false;
    return [service, ...[service.pre_start ?? []].flat()].some(reads) || receives(service.extends?.service ?? service.extends, [...seen, name]);
  };
  return Object.keys(services).filter((name) => receives(name)).sort();
}

// Puts a password in .env: { env, inFile }, inFile being empty when what the file
// says of it does not change. A variable that a service receives is left to it.
export function keepPassword(compose, env, volume, password, written) {
  const mentions = (name) => (compose.match(new RegExp(`\\b${name}\\b`, 'g')) ?? []).length;
  const value = password.replaceAll(',', ',,');
  const own = variableOf(written);
  if (own && mentions(own) === 1 && !envFileReaders(compose).length) return { env: setVariable(env, own, value), inFile: '' };
  const base = `${volume.replace(/^(?=\d)/, 'share_').replace(/\W/g, '_').toUpperCase()}_PASSWORD`;
  const taken = (name) => mentions(name) > 0 || env.split('\n').some((l) => l.split('=')[0].replace(/^\s*export /, '').trim() === name);
  let name = base;
  for (let i = 2; taken(name); i++) name = `${base}_${i}`;
  return { env: setVariable(env, name, value), inFile: `\${${name}}` };
}

function setVariable(env, name, value) {
  const line = `${name}=${/["$\\]/.test(value) && !value.includes("'") ? `'${value}'` : `"${value}"`}`;
  const lines = env.split('\n');
  const at = lines.findLastIndex((l) => l.includes('=') && l.split('=')[0].replace(/^\s*export /, '').trim() === name);
  if (at >= 0) lines[at] = (/^\s*export /.test(lines[at]) ? 'export ' : '') + line;
  else lines.splice(lines.at(-1) ? lines.length : -1, lines.at(-1) ? 0 : 1, line, '');
  return lines.join('\n');
}
