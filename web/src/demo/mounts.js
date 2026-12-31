// The mounts of a service in the static demo, read and written as the server does
// (internal/stacks/mounts.go), for the block style that compose.js understands.
import { checkMemory, readLongMemory, readTmpfs, sameMode, sizeText, writeTmpfs } from './memory.js';
import { parseYaml } from './yaml.js';

const indentOf = (line) => line.length - line.trimStart().length;
const isItem = (line) => /^\s*-(\s|$)/.test(line);
const says = (line) => !!line.trim() && !line.trim().startsWith('#');
const quoted = (s) => (/^[\w./@${}:,=-]+$/.test(s) && !/^\d+$/.test(s) ? s : JSON.stringify(s));

const read = (text) => {
  try {
    return parseYaml(text);
  } catch {
    return undefined; // not for the reader of the demo
  }
};

const refused = (field, message) => Object.assign(new Error(`mounts: ${message}`), { field });

function check(m) {
  const bare = (s) => s.replace(/\$\{[^{}]*\}/g, '');
  if (!['volume', 'bind', 'tmpfs'].includes(m.type)) return refused('type', `unknown type "${m.type}" (volume, bind or tmpfs)`);
  if (!m.target.startsWith('/') || /[:\s]/.test(bare(m.target))) return refused('target', `the container path "${m.target}" must be absolute (/data), without ':' or spaces`);
  if (m.type === 'tmpfs') return checkMemory(m, refused) ?? checkParts(m);
  if (m.size) return refused('size', 'only a folder kept in memory has a size');
  if (m.mode) return refused('mode', 'only a folder kept in memory has permissions');
  if (/[:\r\n]/.test(bare(m.source))) return refused('source', `the source "${m.source}" cannot contain ':'`);
  const part = checkParts(m);
  if (part) return part;
  if (m.type === 'bind') return /^(\/|\.\/|\.\.\/|\$|\.$)/.test(m.source) ? null : refused('source', `the host path "${m.source}" must be absolute (/srv/…) or relative to the stack (./data)`);
  if (!m.source) return m.read_only ? refused('read_only', 'an anonymous volume cannot be read-only') : null;
  return /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$/.test(m.source) ? null : refused('source', `invalid volume name "${m.source}"`);
}

// As internal/stacks/mount_parts.go: the disks mounted later in a host folder, and
// one folder of a volume.
function checkParts(m) {
  if (m.later_disks && m.type !== 'bind') return refused('later_disks', 'only a host folder can follow the disks mounted later in it');
  if (!m.sub_folder) return null;
  if (m.type !== 'volume' || !m.source) return refused('sub_folder', 'only a volume with a name can be mounted by one of its folders');
  const outside = m.sub_folder.startsWith('/') || /(^|\/)\.\.(\/|$)|[\r\n]/.test(m.sub_folder.replace(/\$\{[^{}]*\}/g, ''));
  return outside ? refused('sub_folder', "the sub-folder must be a path inside the volume (films/new), without a '/' first and without '..'") : null;
}
const SHORT_OPTIONS = ['', ':rw', ':ro', ':rslave', ':rw,rslave', ':rslave,rw', ':ro,rslave', ':rslave,ro'];

// The only option of a key of the long syntax, when that is all it has.
function only(v, key, option) {
  const of = v[key];
  return of && typeof of === 'object' && Object.keys(of).join() === option && typeof of[option] === 'string' ? of[option] : '';
}

const paths = (m) => `${m.source ? `${m.source}:` : ''}${m.target}`;
const short = (m) => [paths(m), [m.read_only && 'ro', m.later_disks && 'rslave'].filter(Boolean).join(',')].filter(Boolean).join(':');
const sameMount = (a, b) => ['type', 'source', 'target', 'read_only', 'later_disks', 'sub_folder'].every((k) => (a[k] || '') === (b[k] || '')) && (a.size || 0) === (b.size || 0) && sameMode(a.mode) === sameMode(b.mode);
// One without a size can be edited: it gets one then.
const checkRead = (m) => check(m.no_size ? { ...m, size: 2 ** 20 } : m);

function readShort(s) {
  const parts = s.match(/(\$\{[^}]*\}|[^:])+/g) || [];
  const [source, target, options = ''] = parts.length > 1 ? parts : ['', parts[0] || ''];
  const m = { type: /^[/.~]/.test(source) ? 'bind' : 'volume', source, target, read_only: options.split(',').includes('ro'), later_disks: options.split(',').includes('rslave'), sub_folder: '' };
  // Compose looks at the value of a variable to tell a folder from a volume, and
  // takes one letter for a Windows drive.
  if (/^\$/.test(source) || parts.length > 3) m.type = 'other';
  else if (/^[^.]$/.test(source)) [m.source, m.target] = ['', `${source}:${target}`];
  return { ...m, editable: !check(m) && s.startsWith(paths(m)) && SHORT_OPTIONS.includes(s.slice(paths(m).length)) };
}

function readLong(v) {
  const text = (k) => (typeof v[k] === 'string' ? v[k] : '');
  const m = { type: ['volume', 'bind', 'tmpfs'].includes(v.type) ? v.type : 'other', source: text('source'), target: text('target'), read_only: v.read_only === true, later_disks: only(v, 'bind', 'propagation') === 'rslave', sub_folder: only(v, 'volume', 'subpath') };
  const [memory, understood] = m.type === 'tmpfs' ? readLongMemory(v.tmpfs) : [{}, v.tmpfs === undefined];
  const known = understood && Object.entries(v).every(([k, x]) => (k === 'read_only' ? typeof x === 'boolean' : k === 'tmpfs' ? true : k === 'bind' ? m.later_disks : k === 'volume' ? !!m.sub_folder : ['type', 'source', 'target'].includes(k) && typeof x === 'string'));
  return { ...m, ...memory, editable: known && !checkRead({ ...m, ...memory }) };
}

// An entry on one line: a text alone as it is, one inside a list or a map in quotes
// when it needs them there.
const oneLine = (v, inside = false) => {
  if (Array.isArray(v)) return `[${v.map((x) => oneLine(x, true)).join(', ')}]`;
  if (v && typeof v === 'object') return `{${Object.entries(v).map(([k, x]) => `${k}: ${oneLine(x, true)}`).join(', ')}}`;
  return inside && /[{}[\],]|: | #/.test(String(v)) ? `'${String(v).replaceAll("'", "''")}'` : String(v);
};

function readMount(key, value, raw) {
  let m = { type: 'other', source: '', target: '', read_only: false, later_disks: false, sub_folder: '', editable: false };
  if (key === 'tmpfs' && typeof value === 'string') {
    const [memory, understood] = readTmpfs(value);
    m = { ...m, ...memory, editable: understood && !checkRead(memory) };
  } else if (key === 'volumes' && typeof value === 'string') m = readShort(value);
  else if (key === 'volumes' && value && typeof value === 'object' && !Array.isArray(value)) m = readLong(value);
  return m.editable ? m : { ...m, text: value === undefined ? raw : oneLine(value) };
}

// The lines [at, to) of a key of the service, and its entries with their own lines;
// those written on the line of the key have none.
function listOf(lines, start, end, key) {
  let at = start + 1;
  while (at < end && !(indentOf(lines[at]) === 4 && lines[at].trim().startsWith(`${key}:`))) at++;
  if (at >= end) return null;
  let to = at + 1;
  while (to < end && (!says(lines[to]) || indentOf(lines[to]) > 4 || isItem(lines[to]))) to++;
  while (!says(lines[to - 1])) to--;
  const list = { key, at, to, indent: 6, entries: [] };
  const add = (value, own) => list.entries.push({ own, value, mount: { id: `${key}/${list.entries.length}`, ...readMount(key, value, (own || []).join('\n').trim()) } });
  if (to === at + 1) {
    const value = read(lines[at].trim())?.[key];
    if (typeof value === 'string') list.single = lines[at].match(/\s+#.*$/)?.[0] ?? ''; // its comment
    for (const v of Array.isArray(value) ? value : [value]) if (v !== null && v !== undefined) add(v);
    return list;
  }
  const first = lines.slice(at + 1, to).find(says);
  list.indent = indentOf(first);
  let from = at + 1;
  while (from < to) {
    let next = from;
    while (!says(lines[next])) next++; // the comments above an entry are its own
    next++;
    while (next < to && !(indentOf(lines[next]) === list.indent && isItem(lines[next])) && says(lines[next])) next++;
    const own = lines.slice(from, next);
    add(read(own.join('\n'))?.[0], own);
    from = next;
  }
  return list;
}

const listsOf = (lines, start, end) => ['volumes', 'tmpfs'].map((key) => listOf(lines, start, end, key)).filter(Boolean);

export const mountsOf = (lines, start, end) => listsOf(lines, start, end).flatMap((l) => l.entries.map((e) => e.mount));

// The lines of a mount: in the syntax it had, or the long one when the short one
// does not say it all.
function write(m, indent, was) {
  const pad = ' '.repeat(indent);
  const above = was?.own?.slice(0, was.own.findIndex(says)) ?? [];
  const line = was?.own?.find(says) ?? '';
  const comment = line.match(/\s+#.*$/)?.[0] ?? '';
  if (was?.mount.id.startsWith('tmpfs/')) return [...above, `${pad}- ${quoted(writeTmpfs(m, was.mount, was.value))}${comment}`];
  const long = !!was && !!was.own && /^\s*-\s*(\{|\w+:(\s|$))/.test(line);
  if (!long && sameMount(readShort(short(m)), m)) return [...above, `${pad}- ${quoted(short(m))}${comment}`];
  const fields = [['type', m.type], ['source', m.source && quoted(m.source)], ['target', quoted(m.target)], ['read_only', m.read_only && 'true'], ['bind', m.later_disks && `\n${pad}    propagation: rslave`], ['volume', m.sub_folder && `\n${pad}    subpath: ${quoted(m.sub_folder)}`]].filter(([, v]) => v);
  if (m.type === 'tmpfs') fields.push(['tmpfs', `\n${pad}    size: ${sizeText(m.size)}${m.mode && `\n${pad}    mode: 0${sameMode(m.mode).replace(/^0+/, '')}`}`]);
  return [...above, ...fields.map(([k, v], i) => `${pad}${i ? '  ' : '- '}${k}:${v.startsWith('\n') ? '' : ' '}${v}${i ? '' : comment}`).join('\n').split('\n')];
}

// Gives a service the mounts of an edit: the new lines of the file, and the
// volumes that have to be declared.
export function editMounts(lines, start, end, sent) {
  const lists = listsOf(lines, start, end);
  const entries = new Map(lists.flatMap((l) => l.entries.map((e) => [e.mount.id, e])));
  const result = new Map(); // by id: null when it was not changed
  const [added, volumes, given] = [[], [], new Set()];
  sent.forEach((m, i) => {
    const fail = (field, message) => { throw refused(`mounts.${i}${field}`, message); };
    const was = m.id ? entries.get(m.id) : null;
    if (m.id) {
      if (!was) fail('', 'the file has no such mount');
      if (given.has(m.id)) fail('', 'the same mount is given twice');
      given.add(m.id);
      if (sameMount(m, was.mount)) return void result.set(m.id, null);
      if (!was.mount.editable) fail('', `"${was.mount.text}" can only be changed in compose.yaml`);
    }
    m = { ...m, source: (m.source || '').trim(), target: (m.target || '').trim(), read_only: !!m.read_only, later_disks: !!m.later_disks, sub_folder: (m.sub_folder || '').trim(), size: m.size || 0, mode: (m.mode || '').trim() };
    const wrong = check(m);
    if (wrong) throw Object.assign(wrong, { field: `mounts.${i}.${wrong.field}` });
    if (m.type === 'volume' && m.source) volumes.push(m);
    if (was && (m.type === 'tmpfs' || !m.id.startsWith('tmpfs/'))) result.set(m.id, m);
    else added.push(m);
  });

  const out = [...lines];
  let news = added;
  // From the end, so that the places of the others stay right.
  for (const l of lists.sort((a, b) => b.at - a.at)) {
    const extra = l.key === 'volumes' ? added : [];
    if (extra.length) news = [];
    if (!extra.length && l.entries.every((e) => result.get(e.mount.id) === null)) continue;
    const kept = l.entries.filter((e) => result.has(e.mount.id)).flatMap((e) => {
      const m = result.get(e.mount.id);
      if (m) return write(m, l.indent, e);
      return e.own ?? [`${' '.repeat(l.indent)}- ${typeof e.value === 'string' ? quoted(e.value) : e.mount.text}`];
    });
    const next = [...kept, ...extra.flatMap((m) => write(m, l.indent))];
    if (l.single !== undefined && next.length === 1) out.splice(l.at, 1, next[0].replace(/^\s*- /, `    ${l.key}: `) + l.single);
    else out.splice(l.at, l.to - l.at, ...(next.length ? [`    ${l.key}:`, ...next] : []));
  }
  if (news.length) {
    let to = end + out.length - lines.length;
    while (!out[to - 1].trim()) to--;
    out.splice(to, 0, '    volumes:', ...news.flatMap((m) => write(m, 6)));
  }
  return { lines: out, volumes };
}
