// The mounts kept in memory of the static demo, read and written as the server does
// (internal/stacks/memory.go).
const MB = 2 ** 20;
const UNITS = { '': 1, b: 1, k: 2 ** 10, m: MB, g: 2 ** 30 };

const modeText = (n) => n.toString(8).padStart(4, '0');
export const sameMode = (mode = '') => (/^[0-7]{3,4}$/.test(mode) ? mode.padStart(4, '0') : mode);
export const sizeText = (size) => (size % UNITS.g === 0 ? `${size / UNITS.g}g` : `${size / MB}m`);

export function checkMemory(m, refused) {
  if (m.source) return refused('source', 'a folder kept in memory has no source');
  if (m.read_only) return refused('read_only', 'a folder kept in memory cannot be read-only: it starts empty');
  if (!m.size) return refused('size', 'a folder kept in memory needs a size');
  if (m.size < 0 || m.size % MB) return refused('size', 'the size must be a whole number of MB or GB, above zero');
  if (m.mode && (!/^[0-7]{3,4}$/.test(m.mode) || !/[1-7]/.test(m.mode))) return refused('mode', `the permissions "${m.mode}" must be 3 or 4 digits from 0 to 7, such as 1777 or 0700`);
  return null;
}

// The tmpfs options of the long syntax: [fields, all understood].
export function readLongMemory(options) {
  const m = { size: 0, mode: '', no_size: true };
  if (options === undefined) return [m, true];
  if (!options || typeof options !== 'object' || Array.isArray(options)) return [m, false];
  let understood = true;
  for (const [k, v] of Object.entries(options)) {
    if (k === 'size' && typeof v === 'string') {
      const [, n, unit] = /^(\d+(?:\.\d+)?) ?([bkmg]?)(?:i?b)?$/i.exec(v) ?? [];
      m.size = n ? Math.floor(n * UNITS[unit.toLowerCase()]) : 0;
      m.no_size = !!n && !m.size;
      understood &&= !!n;
    } else if (k === 'mode' && /^(0|0o?[0-7]{1,4})$/.test(v)) {
      const mode = parseInt(v.replace('o', ''), 8);
      m.mode = mode ? modeText(mode) : '';
    } else understood = false; // a mode like 448 also: this reader does not tell it from '448'
  }
  return [m, understood];
}

// Where the path of "target:options" ends: not in a variable.
function cut(entry) {
  const at = entry.replace(/\$\{[^{}]*\}/g, (v) => '_'.repeat(v.length)).indexOf(':');
  return at < 0 ? [entry, []] : [entry.slice(0, at), entry.slice(at + 1).split(',')];
}

// An entry of the tmpfs key: [fields, all understood].
export function readTmpfs(entry) {
  const [target, options] = cut(entry);
  const m = { type: 'tmpfs', source: '', target, read_only: false, size: 0, mode: '', no_size: true };
  let understood = true;
  const seen = new Set();
  for (const o of options) {
    const [key, value = ''] = o.split('=');
    if (seen.has(key)) understood = false;
    seen.add(key);
    const size = /^(0|[1-9]\d*)([kmg]?)$/i.exec(value);
    if (key === 'size') {
      m.size = size ? size[1] * UNITS[size[2].toLowerCase()] : 0;
      m.no_size = !!size && !m.size;
      if (!m.size) understood = false;
    } else if (key === 'mode' && /^[0-7]{1,5}$/.test(value) && parseInt(value, 8) > 0 && parseInt(value, 8) <= 0o7777) m.mode = modeText(parseInt(value, 8));
    else {
      understood = false;
      if (key === 'ro') m.read_only = true;
      if (o.includes('$')) m.no_size = false;
    }
  }
  return [m, understood];
}

// The text of an entry of the tmpfs key that changed, from the one it had.
export function writeTmpfs(m, was, entry) {
  let [, options] = cut(entry);
  const set = (key, value) => {
    const at = options.findIndex((o) => o.startsWith(`${key}=`));
    if (!value) options = options.filter((_, i) => i !== at);
    else if (at < 0) options.push(`${key}=${value}`);
    else options[at] = `${key}=${value}`;
  };
  if (m.size !== was.size) set('size', sizeText(m.size));
  if (sameMode(m.mode) !== sameMode(was.mode)) set('mode', sameMode(m.mode));
  return m.target + (options.length ? `:${options.join(',')}` : '');
}
