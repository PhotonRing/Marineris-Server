// Checks the relative links of the documentation: the file is there, and so is
// the heading an anchor names. Addresses on the web are not tried, nor is
// CHANGELOG.md read: what it named at a release may be gone since.
// Usage: node scripts/check-links.mjs
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';

process.chdir(path.join(import.meta.dirname, '..'));

const files = execFileSync('git', ['ls-files', '-z', '--cached', '--others', '--exclude-standard', '*.md'], { encoding: 'utf8' })
  .split('\0')
  .filter((file) => file && file !== 'CHANGELOG.md' && existsSync(file));
const read = (file) => readFileSync(file, 'utf8').replace(/^( *)(```|~~~)[^]*?^\1\2/gm, '');

// As GitHub names them: a heading seen again gets -1, -2...
function anchors(file) {
  const seen = new Map();
  const text = read(file);
  const names = [...text.matchAll(/^#+ +(.*?) *#*$/gm)].map(([, heading]) => {
    const name = heading
      .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
      .replace(/[`*]/g, '')
      .toLowerCase()
      .replace(/[^\p{L}\p{N}_\- ]/gu, '')
      .replaceAll(' ', '-');
    const times = seen.get(name) ?? 0;
    seen.set(name, times + 1);
    return times ? `${name}-${times}` : name;
  });
  return new Set([...names, ...[...text.matchAll(/<a (?:id|name)="([^"]+)"/g)].map((m) => m[1])]);
}

let broken = 0;
for (const file of files) {
  for (const [, link] of read(file).replace(/`[^`\n]*`/g, '').matchAll(/\]\(([^)\s]+)(?: "[^"]*")?\)/g)) {
    if (/^[a-z][a-z+.-]*:/i.test(link)) continue;
    const [target, anchor] = link.split('#');
    const to = target ? path.join(path.dirname(file), decodeURIComponent(target)) : file;
    if (existsSync(to) && (!anchor || !to.endsWith('.md') || anchors(to).has(anchor))) continue;
    console.error(`${file}: broken link ${link}`);
    broken++;
  }
}
if (broken) process.exit(1);
console.log(`the links of ${files.length} files are fine`);
