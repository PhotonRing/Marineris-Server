// A small YAML reader for the compose files of the static demo, which has no
// YAML library: block and flow lists and maps, quotes, comments and block
// texts. Anchors, tags and several documents are for the real server.
// Scalars are strings, except true, false and null.

const unread = () => new Error('the demo does not read this YAML; the real server does');

function scalar(text) {
  if (/^(true|True|TRUE)$/.test(text)) return true;
  if (/^(false|False|FALSE)$/.test(text)) return false;
  if (/^(|~|null|Null|NULL)$/.test(text)) return null;
  if (/^[&*!|>%@`]/.test(text)) throw unread();
  return text;
}

const unescape = (s) => {
  try {
    return JSON.parse(`"${s}"`);
  } catch {
    throw unread();
  }
};

// Reads a quoted text at the start of s: [value, length].
function quoted(s) {
  const m = s.match(/^"((?:[^"\\]|\\.)*)"/) || s.match(/^'((?:[^']|'')*)'/);
  if (!m) throw unread();
  return [s[0] === '"' ? unescape(m[1]) : m[1].replaceAll("''", "'"), m[0].length];
}

function put(map, key, value) {
  if (Object.hasOwn(map, key)) throw new Error(`invalid YAML: mapping key "${key}" already defined`);
  Object.defineProperty(map, key, { value, enumerable: true, configurable: true, writable: true });
}

// Reads a flow value ([a, b], {a: b} or a scalar) from s, which has no comment.
function flow(s) {
  let at = 0;
  const space = () => { while (/\s/.test(s[at] || '')) at++; };
  const plain = (stop) => {
    if (s[at] === '"' || s[at] === "'") {
      const [value, length] = quoted(s.slice(at));
      at += length;
      return { value };
    }
    const from = at;
    while (at < s.length && !stop.includes(s[at]) && !(s[at] === ':' && (at + 1 === s.length || /[\s,\]}]/.test(s[at + 1])))) at++;
    return { value: scalar(s.slice(from, at).trim()), text: s.slice(from, at).trim() };
  };
  const value = () => {
    space();
    const open = s[at];
    if (open !== '[' && open !== '{') return plain(',]}').value;
    const close = open === '[' ? ']' : '}';
    const out = open === '[' ? [] : {};
    at++;
    for (space(); s[at] !== close; space()) {
      if (at >= s.length) throw unread();
      if (open === '[') out.push(value());
      else {
        const k = plain(',}');
        space();
        let v = null;
        if (s[at] === ':') {
          at++;
          v = value();
        }
        put(out, String(k.text ?? k.value), v);
      }
      space();
      if (s[at] === ',') at++;
      else if (s[at] !== close) throw unread();
    }
    at++;
    return out;
  };
  const out = value();
  space();
  if (at !== s.length) throw unread();
  return out;
}

// The line without its comment.
function uncomment(line) {
  let quote = '';
  for (let i = 0; i < line.length; i++) {
    const c = line[i];
    if (quote) {
      if (c === '\\' && quote === '"') i++;
      else if (c === quote) quote = '';
    } else if ((c === '"' || c === "'") && /(^|[\s[{,])$/.test(line.slice(0, i))) quote = c;
    else if (c === '#' && (i === 0 || /\s/.test(line[i - 1]))) return line.slice(0, i).trimEnd();
  }
  return line.trimEnd();
}

const KEY = /^("(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|[^\s"'[{#&*!|>%@`-][^#]*?|-[^\s#][^#]*?):(?:\s+(.*))?$/;

export function parseYaml(text) {
  const raw = text.split('\n').map((l) => l.replace(/\r$/, ''));
  const lines = raw.map((l, n) => ({ n, indent: l.length - l.trimStart().length, text: uncomment(l).trim() })).filter((l) => l.text);
  if (lines[0]?.text === '---') lines.shift();
  let i = 0;

  // The value written after "key:" or "- ", or below it.
  const after = (rest, indent, inMap) => {
    if (rest) {
      if (/^[|>][+-]?$/.test(rest)) {
        const from = lines[i - 1].n + 1;
        let to = from;
        while (to < raw.length && (!raw[to].trim() || raw[to].search(/\S/) > indent)) to++;
        while (i < lines.length && lines[i].n < to) i++;
        const block = raw.slice(from, to);
        const cut = Math.min(...block.filter((l) => l.trim()).map((l) => l.search(/\S/)));
        return block.map((l) => l.slice(cut)).join(rest[0] === '|' ? '\n' : ' ').trimEnd() + (rest[1] === '-' ? '' : '\n');
      }
      // A flow value may go on over the next lines.
      let whole = rest;
      if (/^[[{]/.test(rest)) {
        for (;;) {
          try {
            return flow(whole);
          } catch (err) {
            if (i >= lines.length || lines[i].indent <= indent) throw err;
            whole += ` ${lines[i++].text}`;
          }
        }
      }
      if (/^["']/.test(rest)) {
        const [value, length] = quoted(rest);
        if (length !== rest.length) throw unread();
        return value;
      }
      if (i < lines.length && lines[i].indent > indent) throw unread();
      return scalar(rest);
    }
    if (i >= lines.length) return null;
    // A list may be at the same indentation as its key.
    if (lines[i].indent > indent || (inMap && lines[i].indent === indent && /^-(\s|$)/.test(lines[i].text))) return block(lines[i].indent);
    return null;
  };

  const block = (indent) => {
    if (/^-(\s|$)/.test(lines[i].text)) {
      const out = [];
      while (i < lines.length && lines[i].indent === indent && /^-(\s|$)/.test(lines[i].text)) {
        const line = lines[i];
        const rest = line.text.slice(1).trimStart();
        if (rest && !/^[[{"']/.test(rest) && KEY.test(rest)) {
          // A map that starts on the line of the dash.
          line.indent += line.text.length - rest.length;
          line.text = rest;
          out.push(block(line.indent));
        } else {
          i++;
          out.push(after(rest, indent, false));
        }
      }
      if (i < lines.length && lines[i].indent > indent) throw unread();
      return out;
    }
    if (!KEY.test(lines[i].text)) return after(lines[i++].text, -1, false);
    const out = {};
    while (i < lines.length && lines[i].indent === indent) {
      const m = lines[i].text.match(KEY);
      if (!m) break;
      i++;
      const key = /^["']/.test(m[1]) ? quoted(m[1])[0] : m[1].trim();
      if (key === '<<') throw unread();
      put(out, key, after(m[2], indent, true));
    }
    if (i < lines.length && lines[i].indent > indent) throw unread();
    return out;
  };

  if (!lines.length) return null;
  const out = block(lines[0].indent);
  if (i < lines.length) throw unread();
  return out;
}
