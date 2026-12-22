// The rules of texts shown to every User, with the server's messages
// (internal/validate/title.go).

const HIDDEN = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}\u2800]/u;
const EMOJI = /(?![\0-\x7f\p{Emoji_Modifier}\p{Regional_Indicator}])\p{Emoji}/u;
// Letters of everyday Armenian, Thai and Lao that Unicode treats as a form of
// two others of the same script.
const ORDINARY = '\u0587\u0e33\u0eb3\u0edc\u0edd';

// Unicode treats some characters as a form of others (circled or full-width
// letters, "℀"), which they can turn back into.
const otherForm = (c) => !ORDINARY.includes(c) && c.normalize('NFKD') !== c.normalize('NFD');
const plain = (c) => !HIDDEN.test(c) && !otherForm(c);
const isLetter = (c) => /\p{L}/u.test(c) && plain(c);
const isWord = (c) => (/[\p{L}\p{Nd}]/u.test(c) || EMOJI.test(c)) && plain(c);
const isAccent = (c) => /[\p{Mn}\p{Mc}]/u.test(c) && plain(c);

const shown = (c) => (HIDDEN.test(c) || /[\p{C}\p{Z}\p{M}]/u.test(c) ? `U+${c.codePointAt(0).toString(16).toUpperCase().padStart(4, '0')}` : `"${c}"`);

// The text as the server checks and stores it: without the variation
// selectors phones add to emoji, nor spaces around.
export function sharedText(s) {
  return String(s ?? '').replace(/[\ufe0e\ufe0f]/g, '').trim();
}

// Why the server refuses a Hub title or a brand name; '' when it does not.
export function titleError(s) {
  const chars = [...s];
  const bad = new Set();
  let dot = false;
  let letter = false; // what the character before is
  let word = false;
  chars.forEach((c, i) => {
    if (letter && isAccent(c)) return;
    if (c === '.') dot ||= word && i + 1 < chars.length && isWord(chars[i + 1]);
    else if (!isWord(c) && !" '’()&!?,+_-".includes(c)) bad.add(shown(c));
    letter = isLetter(c);
    word = isWord(c);
  });
  if (bad.size) return `must not contain ${[...bad].join(', ')}; allowed: letters, digits, spaces, simple emoji and ' ’ ( ) & ! ? , + _ - .`;
  return dot ? 'must not have a dot between two letters, digits or emoji' : '';
}

// Why the server refuses a route's title or subtitle; '' when it does not.
export function visibleTextError(s) {
  const bad = new Set([...s].filter((c) => HIDDEN.test(c)).map(shown));
  return bad.size ? `must not contain control or invisible characters (${[...bad].join(', ')})` : '';
}
