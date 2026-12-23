// Runs `npm ci` in the current folder, unless node_modules already holds what
// package-lock.json asks for: npm ci deletes node_modules first, under
// whatever is using it (a Playwright run, a dev server).
// Usage: node <path>/npm-ci-if-needed.mjs
import { execSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import { isDeepStrictEqual } from 'node:util';

const packages = (file) => {
  const { '': _root, ...others } = JSON.parse(readFileSync(file, 'utf8')).packages;
  return others;
};

// npm writes there what it installed: the same entries as package-lock.json,
// without the optional ones made for other systems.
const installed = 'node_modules/.package-lock.json';

function upToDate() {
  if (!existsSync(installed)) return false;
  const want = packages('package-lock.json');
  const have = packages(installed);
  return (
    Object.keys(have).every((name) => isDeepStrictEqual(have[name], want[name]) && existsSync(name)) &&
    Object.keys(want).every((name) => name in have || want[name].optional)
  );
}

if (!upToDate()) execSync('npm ci --no-audit --no-fund --silent', { stdio: 'inherit' });
