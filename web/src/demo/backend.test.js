import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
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

test("the Visitors' Hub follows the rules of the server", async (t) => {
  const handle = await demo(t);
  const settings = (change) => handle('GET', '/api/settings').then(({ data }) => handle('PUT', '/api/settings', { ...data, ...change }));
  const titles = async () => (await handle('GET', '/api/visitors/hub')).data.tiles.map((x) => x.title);
  const signIn = () => handle('POST', '/api/auth/login/mfa', { code: '123456' });

  // The whole answer, as internal/api/visitors_test.go compares it.
  await handle('POST', '/api/auth/logout');
  const { status, data } = await handle('GET', '/api/visitors/hub');
  assert.equal(status, 200);
  const [blog, docs] = data.tiles;
  assert.match(blog.icon, /^data:image\/svg/);
  assert.deepEqual(data, {
    title: 'Marineris', background: true, brand: { name: 'Marineris', accent: '', favicon: '', logo: '', background: '' },
    tiles: [
      { id: 5, title: 'Blog', subtitle: 'News of the family', url: 'https://blog.mars.example/', icon: blog.icon },
      { id: docs.id, title: 'Documentation', subtitle: 'Static site', url: 'https://docs.valles.example/', icon: '' },
    ],
  });
  assert.equal((await handle('GET', '/api/meta')).data.hub_open_to_visitors, true);
  assert.equal((await handle('GET', '/api/hub')).status, 401);

  // A Public route shown to Users only is on their Hub alone.
  await signIn();
  const all = (await handle('GET', '/api/routes')).data;
  assert.ok(all.some((r) => r.auth === 'none' && r.hub.visibility === 'users'));
  assert.ok((await handle('GET', '/api/hub')).data.tiles.some((x) => x.title === 'File sharing'));

  // Off, or no longer Public: gone at once.
  const change = (name, body) => {
    const { hub, ...rest } = all.find((r) => r.name === name);
    return handle('PUT', `/api/routes/${rest.id}`, { ...rest, allow_list: undefined, ...body });
  };
  await change('blog', { enabled: false });
  assert.deepEqual(await titles(), ['Documentation']);
  await change('docs', { auth: 'authelia' });
  assert.deepEqual(await titles(), []);

  await settings({ hub_open_to_visitors: false });
  assert.equal((await handle('GET', '/api/visitors/hub')).status, 404);
  assert.equal((await handle('GET', '/api/meta')).data.hub_open_to_visitors, false);
});

test('Visitors reach the paths the server gives Authelia, and no other', async (t) => {
  const source = readFileSync(new URL('../../../internal/authelia/authelia.go', import.meta.url), 'utf8');
  const paths = [...source.match(/^var visitorsPaths = \[\]string\{\n([^}]*)^\}/m)[1].matchAll(/`(.+)`/g)].map((m) => m[1]);
  assert.ok(paths.length > 0);
  const handle = await demo(t);
  const { rules } = (await handle('GET', '/api/config/summary')).data.authelia;
  assert.deepEqual(rules.filter((r) => r.policy === 'bypass').map((r) => r.resources), [paths]);
});
