// The demo's backend for the tests of Node, which cannot read what Vite does.
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createServer } from 'vite';

// The files of tests run at the same time, each in a process: with one cache for
// all, empty as in the CI, their servers rename its folders under each other.
const cacheDir = mkdtempSync(join(tmpdir(), 'marineris-vite-'));
process.on('exit', () => rmSync(cacheDir, { recursive: true, force: true }));

// The module src/demo/backend.js, until the end of the test t.
export async function loadBackend(t) {
  const vite = await createServer({
    root: new URL('../..', import.meta.url).pathname,
    cacheDir,
    server: { middlewareMode: true, watch: null, ws: false },
    appType: 'custom',
    logLevel: 'error',
  });
  t.after(() => vite.close());
  return vite.ssrLoadModule('/src/demo/backend.js');
}
