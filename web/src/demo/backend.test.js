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
  t.mock.timers.enable({ apis: ['Date'], now: Date.UTC(2026, 5, 18, 14) });
  const jellyfin = async (stack) => (await handle('GET', `/api/stacks/${stack}/services/jellyfin/measurements?period=90d`)).data;
  const server = async () => (await handle('GET', '/api/measurements/server?period=90d')).data.memory;
  const known = (s) => s.values.filter((v) => v !== null).length;
  const before = await jellyfin('media');
  const whole = await server();
  assert.ok(known(before.memory) > 300);
  const compose = 'services:\n  jellyfin:\n    image: jellyfin/jellyfin:10.11\n';
  await handle('POST', '/api/stacks/media/rename', { name: 'films' });
  assert.deepEqual(await jellyfin('films'), before);

  assert.equal((await handle('POST', '/api/stacks', { name: 'media', compose })).status, 200);
  assert.equal(known((await jellyfin('media')).memory), 0);
  await handle('POST', '/api/stacks/media/deploy');
  assert.equal(known((await jellyfin('media')).memory), 1);

  assert.equal((await handle('DELETE', '/api/stacks/films')).status, 200);
  // What it used was used: the server's history stays.
  assert.deepEqual((await server()).values.slice(0, 350), whole.values.slice(0, 350));
  assert.equal((await handle('POST', '/api/stacks', { name: 'films', compose })).status, 200);
  await handle('POST', '/api/stacks/films/deploy');
  assert.equal(known((await jellyfin('films')).memory), 1);
});

test('a service that is stopped keeps its history, and goes on once started', async (t) => {
  const handle = await demo(t);
  const start = Date.UTC(2026, 5, 18, 14);
  t.mock.timers.enable({ apis: ['Date'], now: start });
  const graph = async () => (await handle('GET', '/api/stacks/media/services/jellyfin/measurements?period=1h')).data.cpu;
  const use = async () => (await handle('GET', '/api/measurements/services?period=1h')).data.services.find((s) => s.name === 'jellyfin');
  await handle('POST', '/api/stacks/media/services/jellyfin/stop');
  t.mock.timers.setTime(start + 60_000);
  const stopped = await graph();
  assert.equal(stopped.current, null);
  assert.deepEqual(stopped.values.slice(-6), Array(6).fill(null));
  assert.ok(stopped.average > 0);
  const listed = await use();
  assert.deepEqual([listed.running, listed.cpu.current, listed.container, listed.service_page], [false, null, 'jellyfin', true]);
  await handle('POST', '/api/stacks/media/services/jellyfin/start');
  t.mock.timers.setTime(start + 120_000);
  const again = await graph();
  assert.ok(again.current > 0);
  assert.equal(again.values.slice(-12).filter((v) => v === null).length, 5);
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

const sum = (values) => values.reduce((a, b) => a + b, 0);
const near = (a, b, share, what) => assert.ok(Math.abs(a - b) <= Math.abs(b) * share, `${what}: ${a}, ${b}`);

test('the services add up to no more than the server, at any time of the day', async (t) => {
  const handle = await demo(t);
  const start = Date.UTC(2026, 5, 18);
  t.mock.timers.enable({ apis: ['Date'], now: start });
  for (const hour of [0, 4, 14, 21]) {
    t.mock.timers.setTime(start + hour * 3600_000);
    await Promise.all(['1h', '24h', '7d', '90d'].map(async (period) => {
      const server = (await handle('GET', `/api/measurements/server?period=${period}`)).data;
      const { services } = (await handle('GET', `/api/measurements/services?period=${period}`)).data;
      const now = (of) => sum(services.filter((s) => s.running).map(of));
      for (const [figure, most] of [['cpu', 100], ['memory', server.memory_total]]) {
        const total = now((s) => s[figure].current);
        assert.ok(total > 0 && total < server[figure].current, `${figure}, ${period}, ${hour} h`);
        assert.ok(server[figure].highest < most);
      }
      for (const way of ['in', 'out']) assert.ok(now((s) => s.network[way] ?? 0) < server.network[way].current, `${way}, ${period}, ${hour} h`);
      // Point by point, with all their graphs.
      const graphs = await Promise.all(services.filter((s) => s.container).map(async (s) => (await handle('GET', `/api/containers/${s.container}/measurements?period=${period}`)).data));
      server.cpu.values.forEach((value, i) => value !== null && assert.ok(sum(graphs.map((g) => g.cpu.values[i])) < value, `point ${i}, ${period}`));
    }));
  }
});

test('the periods agree on the time they share', async (t) => {
  const handle = await demo(t);
  t.mock.timers.enable({ apis: ['Date'], now: Date.UTC(2026, 5, 18, 14) });
  const server = async (period) => (await handle('GET', `/api/measurements/server?period=${period}`)).data;
  const [hour, day, week, quarter] = await Promise.all(['1h', '24h', '7d', '90d'].map(server));
  const mean = (s, from, to) => {
    const values = s.values.filter((v, i) => v !== null && Date.parse(s.start) + i * s.step * 1000 >= from && Date.parse(s.start) + i * s.step * 1000 < to);
    return sum(values) / values.length;
  };
  const now = Date.now();
  const noon = Date.UTC(2026, 5, 18, 12); // between two points of every period
  for (const [name, of] of [['cpu', (s) => s.cpu], ['memory', (s) => s.memory], ['received', (s) => s.network.in], ['sent', (s) => s.network.out], ['backup', (s) => s.disks[1].used]]) {
    for (const s of [day, week, quarter]) assert.equal(of(s).current, of(hour).current, name);
    near(mean(of(day), now - 3000_000, now), mean(of(hour), now - 3000_000, now), 0.03, `${name}, the last 50 minutes`);
    near(mean(of(week), now - 20 * 3600_000, now), mean(of(day), now - 20 * 3600_000, now), 0.05, `${name}, the last 20 hours`);
    near(mean(of(quarter), noon - 6 * 86400_000, noon), mean(of(week), noon - 6 * 86400_000, noon), 0.05, `${name}, 6 days`);
  }
});

test('the history tells the same story at each load', async (t) => {
  // A Thursday, at 14:00 where the visitor is.
  const now = new Date(2026, 5, 18, 14).getTime();
  t.mock.timers.enable({ apis: ['Date'], now });
  const [handle, other] = [await demo(t), await demo(t)];
  const server = async (period) => (await handle('GET', `/api/measurements/server?period=${period}`)).data;
  for (const period of ['1h', '24h', '7d', '90d']) assert.deepEqual((await other('GET', `/api/measurements/server?period=${period}`)).data, await server(period));
  const at = (s, date) => s.values[Math.round((date - Date.parse(s.start)) / 1000 / s.step)];
  const gaps = (s) => s.values.filter((v) => v === null).length;

  const [hour, day, week, quarter] = [await server('1h'), await server('24h'), await server('7d'), await server('90d')];
  // Marineris restarted within the hour, the whole server three days ago.
  assert.equal(gaps(hour.cpu), 12);
  assert.ok(gaps(week.cpu) >= 2 && gaps(week.cpu) <= 4);
  // The backup of last night, then a disk that fills up night after night.
  const night = (h, m = 0) => new Date(2026, 5, 18, h, m);
  assert.ok(at(day.cpu, night(3, 45)) > 2 * at(day.cpu, night(2, 45)));
  assert.ok(at(day.disks[1].used, night(5)) > at(day.disks[1].used, night(3)));
  const [first, last] = [quarter.disks[1].used.values[0], quarter.disks[1].used.current];
  assert.ok(first < 0.6 * quarter.disks[1].total && last > 0.85 * quarter.disks[1].total && last < quarter.disks[1].total);
  // The memory on Sunday, and busier evenings than nights.
  assert.ok(at(week.memory, new Date(2026, 5, 14, 17)) > 1.8 * at(week.memory, new Date(2026, 5, 14, 11)));
  const daily = (h) => sum([12, 13, 14, 16, 17].map((d) => at(week.cpu, new Date(2026, 5, d, h, 30))));
  assert.ok(daily(21) > 1.3 * daily(6));
});

test('the first page of the demo has two Alerts, next to Suggestions', async (t) => {
  const { alerts, suggestions } = (await (await demo(t))('GET', '/api/overview')).data;
  assert.equal(alerts.length, 2);
  assert.equal(suggestions.length, 2);
});

test('a stack has the mark of its Alerts, in the list and on its page', async (t) => {
  const handle = await demo(t);
  await handle('POST', '/api/auth/login/mfa', { code: '123456' });
  const page = async (name) => (await handle('GET', `/api/stacks/${name}/services`)).data;
  const listed = async () => (await handle('GET', '/api/stacks')).data.filter((s) => s.alerts).map((s) => [s.name, s.alerts]);
  const mark = { level: 'warning', count: 1 };
  assert.deepEqual(await listed(), [['documents', mark]]);
  assert.deepEqual((await page('documents')).alerts, mark);
  assert.equal((await page('media')).alerts, undefined);
  await handle('POST', '/api/stacks/documents/automatic-failure/close', { started_at: (await page('documents')).automatic_failure.started_at });
  assert.deepEqual(await listed(), []);
});

test('an Alert is muted, unmuted and closed by hand, and joins the history', async (t) => {
  const handle = await demo(t);
  const open = async () => (await handle('GET', '/api/alerts')).data.alerts;
  const bell = async () => (await handle('GET', '/api/auth/session')).data.open_alerts.count;
  const [failure, override] = await open();
  const path = (a, action) => `/api/alerts/${encodeURIComponent(a.id)}/${action}`;
  assert.equal((await handle('POST', path(override, 'mute'))).status, 200);
  assert.deepEqual([(await open()).map((a) => a.muted_by), await bell()], [[undefined, 'admin'], 1]);
  await handle('POST', path(override, 'unmute'));
  assert.deepEqual([(await open()).map((a) => a.muted_by), await bell()], [[undefined, undefined], 2]);
  assert.equal((await handle('POST', path(override, 'close'), {})).status, 409);

  const past = async () => (await handle('GET', '/api/alerts/history?page=1')).data;
  const { total } = await past();
  await handle('POST', path(failure, 'close'), { started_at: failure.update.started_at });
  const after = await past();
  assert.deepEqual([after.total, after.alerts[0].subject, after.alerts[0].why, after.alerts[0].closed_by], [total + 1, 'documents', 'by_hand', 'admin']);
  assert.equal((await handle('POST', path(failure, 'mute'))).status, 404);
  assert.equal(after.alerts.find((a) => a.subject === 'wiki').link, ''); // a deleted stack
});
