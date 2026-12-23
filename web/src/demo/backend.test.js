import test from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'vite';

// The type check and the build pass on a module that throws while loading (a
// constant used before its declaration, for example): the demo would not start.
async function demo(t) {
  const vite = await createServer({
    root: new URL('../..', import.meta.url).pathname,
    server: { middlewareMode: true, watch: null, ws: false },
    appType: 'custom',
    logLevel: 'error',
  });
  t.after(() => vite.close());
  return (await vite.ssrLoadModule('/src/demo/backend.js')).handle;
}

test('the demo starts and answers', async (t) => {
  const handle = await demo(t);
  const meta = await handle('GET', '/api/meta');
  assert.equal(meta.status, 200);
  assert.ok(!('version' in meta.data));
});

test('Hub visibility follows the rules of the server', async (t) => {
  const handle = await demo(t);
  const docs = async () => (await handle('GET', '/api/routes')).data.find((r) => r.name === 'docs');
  const route = await docs();
  const path = `/api/routes/${route.id}`;
  const { hub, ...rest } = route;
  const body = { ...rest, allow_list: undefined };
  assert.equal(hub.visibility, 'everyone');
  for (const refused of [{ ...body, hub: { visibility: 'visitors' } }, { ...body, hub: { visible: true } }, { ...body, auth: 'authelia', hub: { visibility: 'everyone' } }]) {
    const r = await handle('PUT', path, refused);
    assert.deepEqual([r.status, r.data.details], [400, { field: 'visibility' }]);
  }
  await handle('PUT', path, { ...body, auth: 'authelia' });
  assert.equal((await docs()).hub.visibility, 'users');
  await handle('PUT', path, { ...body, auth: 'none' });
  assert.equal((await docs()).hub.visibility, 'users');
});
