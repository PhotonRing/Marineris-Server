import test from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'vite';

// The type check and the build pass on a module that throws while loading (a
// constant used before its declaration, for example): the demo would not start.
test('the demo starts and answers', async (t) => {
  const vite = await createServer({
    root: new URL('../..', import.meta.url).pathname,
    server: { middlewareMode: true, watch: null, ws: false },
    appType: 'custom',
    logLevel: 'error',
  });
  t.after(() => vite.close());
  const { handle } = await vite.ssrLoadModule('/src/demo/backend.js');
  assert.equal((await handle('GET', '/api/meta')).status, 200);
});
