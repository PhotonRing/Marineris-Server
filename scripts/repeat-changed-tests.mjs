// Repeats the tests a branch adds or changes, on 4 processors like the CI's
// runners: a test that depends on speed or on chance fails here first.
//
//   node scripts/repeat-changed-tests.mjs [BASE]   # origin/main by default
//
// - Go: each test function with a changed line, on 4 processors then on one, with
//   the race detector: up to 10 times each, for a minute per package at most (once
//   at least). Not those of the real stack (test/).
// - Browser: each changed file of test/e2e/demo, 5 times.
// - Node: each changed *.test.js of web/, up to 20 times, for a minute at most.
// A changed helper repeats nothing: run the tests that use it. One run at a time.
import { spawnSync } from 'node:child_process';
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { availableParallelism, tmpdir } from 'node:os';
import path from 'node:path';
import process from 'node:process';

const root = path.join(import.meta.dirname, '..');
process.chdir(root);

// Takes turns with the other worktrees: they would share the same processors.
if (process.platform === 'linux' && !process.env.REPEAT_LOCKED) {
  const lock = path.join(tmpdir(), `marineris-repeat-${process.getuid()}.lock`);
  const again = spawnSync('flock', [lock, process.execPath, ...process.argv.slice(1)], { stdio: 'inherit', env: { ...process.env, REPEAT_LOCKED: '1' } });
  if (!again.error) process.exit(again.status ?? 1);
}

const text = (command, ...args) => {
  const r = spawnSync(command, args, { encoding: 'utf8', maxBuffer: 1 << 28 });
  if (r.status !== 0) throw new Error(`${command} ${args.join(' ')}: ${r.stderr || r.error}`);
  return r.stdout;
};

const base = text('git', 'merge-base', process.argv[2] ?? 'origin/main', 'HEAD').trim();

// The lines of each changed file, uncommitted ones included, by number.
const changed = new Map();
let file;
for (const line of text('git', 'diff', '-U0', '--no-prefix', '--no-ext-diff', '--diff-filter=d', base).split('\n')) {
  if (line.startsWith('+++ ')) changed.set((file = line.slice(4).trimEnd()), []);
  const hunk = /^@@ -\S+ \+(\d+)(?:,(\d+))? @@/.exec(line);
  if (hunk) changed.get(file).push([Number(hunk[1]), Number(hunk[1]) + Math.max(Number(hunk[2] ?? 1), 1) - 1]);
}
for (const f of text('git', 'ls-files', '--others', '--exclude-standard').split('\n').filter(Boolean)) changed.set(f, [[1, Infinity]]);

// The test functions of a Go file that hold one of these lines.
function testsIn(name, ranges) {
  const found = [];
  let test, from;
  readFileSync(name, 'utf8').split('\n').forEach((line, i) => {
    const start = /^func (Test\w+)\(/.exec(line);
    if (start) [test, from] = [start[1], i + 1];
    if (line === '}' && test) {
      if (ranges.some(([a, b]) => a <= i + 1 && b >= from)) found.push(test);
      test = undefined;
    }
  });
  return found;
}

const go = new Map();
const demo = [];
const node = [];
for (const [name, ranges] of changed) {
  if (!existsSync(name)) continue;
  if (/^(internal|cmd)\/.*_test\.go$/.test(name)) {
    const tests = testsIn(name, ranges);
    if (tests.length) go.set(path.dirname(name), [...(go.get(path.dirname(name)) ?? []), ...tests]);
  } else if (/^test\/e2e\/demo\/.*\.spec\.js$/.test(name)) demo.push(path.basename(name));
  else if (/^web\/.*\.test\.js$/.test(name)) node.push(path.relative('web', name));
}

const pinned = process.platform === 'linux' && availableParallelism() > 4 && !spawnSync('taskset', ['--version']).error;
let failed = false;
function run(what, command, args, { cwd = root, env = {}, most = 1 } = {}) {
  if (pinned) [command, args] = ['taskset', ['-c', '0-3', command, ...args]];
  const started = Date.now();
  let r, times = 0;
  do {
    r = spawnSync(command, args, { cwd, env: { ...process.env, ...env }, encoding: 'utf8', maxBuffer: 1 << 28 });
    times++;
  } while (r.status === 0 && times < most && Date.now() - started < 60_000);
  const passed = r.status === 0;
  console.log(`== ${what}: ${passed ? 'passed' : 'FAILED'} (${times} of ${most}, ${Math.round((Date.now() - started) / 1000)} s)`);
  if (!passed) {
    failed = true;
    console.log(r.stdout + r.stderr + (r.error ?? ''));
  }
}

// The Go that go.mod names, as in scripts/check.sh.
const wanted = /^go (\S+)/m.exec(readFileSync('go.mod', 'utf8'))[1];
const mise = spawnSync('mise', ['-C', '/', 'where', `go@${wanted}`], { encoding: 'utf8' });
if (mise.status === 0) {
  process.env.GOROOT = mise.stdout.trim();
  process.env.PATH = `${process.env.GOROOT}/bin:${process.env.PATH}`;
}

const tmp = mkdtempSync(path.join(tmpdir(), 'repeat-'));
try {
  for (const [folder, tests] of go) {
    const binary = path.join(tmp, folder.replaceAll('/', '-'));
    text('go', 'test', '-race', '-gcflags=modernc.org/...=-d=checkptr=0', '-c', '-o', binary, `./${folder}`);
    run(`${folder}: ${tests.length} tests, on 4 processors and on one`, binary, [`-test.run=^(${tests.join('|')})$`, '-test.cpu=4,1', '-test.timeout=5m'], { cwd: path.join(root, folder), most: 10 });
  }
  for (const name of node) run(`web/${name}`, process.execPath, ['--test', name], { cwd: path.join(root, 'web'), most: 20 });
  if (demo.length) run(`${demo.join(', ')}, 5 times`, 'scripts/check-browser.sh', ['demo', ...demo, '--repeat-each=5'], { env: { CI: '1' } });
} finally {
  rmSync(tmp, { recursive: true, force: true });
}
if (!go.size && !node.length && !demo.length) console.log('== no test changed');
process.exit(failed ? 1 : 0);
