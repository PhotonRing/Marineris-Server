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

test('what would change a stack is refused during its update', async (t) => {
  const handle = await demo(t);
  await handle('POST', '/api/auth/login/mfa', { code: '123456' });
  const code = async (method, path, body) => (await handle(method, path, body)).data?.code;
  assert.equal((await handle('POST', '/api/stacks/media/services/jellyfin/update')).status, 202);
  const container = (await handle('GET', '/api/containers')).data.find((c) => c.stack === 'media' && c.update_running);
  for (const [method, path] of [
    ['PUT', '/api/stacks/media'], ['DELETE', '/api/stacks/media'],
    ...['accept', 'deploy', 'down', 'restart', 'start', 'rename', 'update'].map((a) => ['POST', `/api/stacks/media/${a}`]),
    ['PUT', '/api/stacks/media/services/jellyfin'], ['PUT', '/api/stacks/media/services/jellyfin/automatic'],
    ...['start', 'stop', 'restart', 'recreate', 'update'].map((a) => ['POST', `/api/stacks/media/services/jellyfin/${a}`]),
    ...['start', 'stop', 'restart'].map((a) => ['POST', `/api/containers/${container.name}/${a}`]),
    ['DELETE', `/api/containers/${container.name}`],
  ]) assert.equal(await code(method, path, {}), 'update_running', `${method} ${path}`);
  assert.equal(await code('PUT', '/api/stacks/media/icons/jellyfin', { name: 'jellyfin' }), undefined);
  assert.equal(await code('POST', '/api/stacks/monitoring/restart'), undefined);
});

test('the notice of an automatic update that failed is closed once, and goes with a success', async (t) => {
  const handle = await demo(t);
  await handle('POST', '/api/auth/login/mfa', { code: '123456' });
  const told = async () => [(await handle('GET', '/api/overview')).data.alerts.filter((a) => a.code === 'automatic_update_failed').map((a) => a.stack), !!(await handle('GET', '/api/stacks/documents/services')).data.automatic_failure];
  const { automatic_failure: failure } = (await handle('GET', '/api/stacks/documents/services')).data;
  assert.deepEqual(await told(), [['documents'], true]);
  await handle('POST', '/api/stacks/documents/automatic-failure/close', { started_at: '2026-01-01T00:00:00Z' });
  assert.deepEqual(await told(), [['documents'], true]);
  await handle('POST', '/api/stacks/documents/automatic-failure/close', { started_at: failure.started_at });
  assert.deepEqual(await told(), [[], false]);
});

test('why the automatic updates skip a stack follows its state', async (t) => {
  const handle = await demo(t);
  await handle('POST', '/api/auth/login/mfa', { code: '123456' });
  const why = async (name) => (await handle('GET', `/api/stacks/${name}/services`)).data.automatic_skipped;
  assert.equal(await why('backup'), 'refused');
  assert.equal(await why('documents'), undefined);
  assert.equal(await why('media'), undefined); // nothing is chosen
  const { compose } = (await handle('GET', '/api/stacks/documents')).data;
  await handle('PUT', '/api/stacks/documents', { compose: `${compose}# seen\n` });
  assert.equal(await why('documents'), 'changes_not_applied');
});

test('the services that share a network follow', async (t) => {
  const handle = await demo(t);
  await handle('POST', '/api/auth/login/mfa', { code: '123456' });
  const { services } = (await handle('GET', '/api/stacks/documents/services')).data;
  assert.deepEqual(services.map((s) => s.followers), [['scanner'], [], []]);
});

test('the measurements follow a renamed stack, and a new one of its former name starts clean', async (t) => {
  const handle = await demo(t);
  const jellyfin = async (stack) => (await handle('GET', `/api/stacks/${stack}/services/jellyfin/measurements?period=90d`)).data;
  const known = (s) => s.values.filter((v) => v !== null).length;
  const before = await jellyfin('media');
  assert.ok(known(before.memory) > 300);
  const { compose } = (await handle('GET', '/api/stacks/media')).data;
  await handle('POST', '/api/stacks/media/rename', { name: 'films' });
  const after = await jellyfin('films');
  assert.equal(after.memory_limit, before.memory_limit);
  assert.deepEqual(after.memory.values.slice(0, 300), before.memory.values.slice(0, 300));

  assert.equal((await handle('POST', '/api/stacks', { name: 'media', compose })).status, 200);
  assert.equal(known((await jellyfin('media')).memory), 0);
  await handle('POST', '/api/stacks/media/deploy');
  assert.ok(known((await jellyfin('media')).memory) <= 1);

  assert.equal((await handle('DELETE', '/api/stacks/films')).status, 200);
  assert.equal((await handle('POST', '/api/stacks', { name: 'films', compose })).status, 200);
  await handle('POST', '/api/stacks/films/deploy');
  assert.ok(known((await jellyfin('films')).memory) <= 1);
});

test('a stack deleted with its volumes leaves those another stack uses, and tells', async (t) => {
  const handle = await demo(t);
  const volumes = async () => (await handle('GET', '/api/volumes')).data.map((v) => v.name).filter((n) => n.startsWith('media_'));
  await handle('POST', '/api/stacks', { name: 'player', compose: 'services: {a: {image: x}}\nvolumes: {films: {external: true, name: media_config}}\n', env: '' });
  assert.deepEqual((await handle('DELETE', '/api/stacks/media?volumes=true')).data, { ok: true, kept_volumes: [{ name: 'media_config', stack: 'player' }] });
  assert.deepEqual(await volumes(), ['media_config']);
  assert.deepEqual((await handle('DELETE', '/api/stacks/player?volumes=false')).data, { ok: true, kept_volumes: [] });
});

test('what the services use agrees with their graphs', async (t) => {
  const handle = await demo(t);
  t.mock.timers.enable({ apis: ['Date'], now: Date.now() });
  const list = async (period) => (await handle('GET', `/api/measurements/services?period=${period}`)).data.services;
  for (const period of ['1h', '24h', '7d', '90d']) {
    const services = await list(period);
    assert.equal(new Set(services.map((s) => `${s.stack}/${s.name}`)).size, services.length);
    await Promise.all(services.filter((v) => v.container).map(async (s) => {
      const graph = (await handle('GET', s.service_page ? `/api/stacks/${s.stack}/services/${s.name}/measurements?period=${period}` : `/api/containers/${s.container}/measurements?period=${period}`)).data;
      for (const figure of ['cpu', 'memory']) for (const of of ['current', 'average', 'highest']) assert.equal(s[figure][of], graph[figure][of], `${s.name}, ${figure}, ${of}, ${period}`);
      assert.deepEqual(s.network, { in: graph.network.in.current, out: graph.network.out.current, elsewhere: graph.network.elsewhere }, s.name);
    }));
    // Removed three days ago.
    const plex = services.find((s) => s.name === 'plex');
    assert.equal(!!plex, ['7d', '90d'].includes(period), period);
    if (plex) assert.deepEqual([plex.cpu.current, plex.container, plex.service_page], [null, '', false]);
  }
  assert.equal((await handle('GET', '/api/measurements/services?period=2h')).status, 400);
});
