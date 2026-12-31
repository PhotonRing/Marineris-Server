// The live logs of the demo: what a visitor reads, and what an open page keeps.
import test from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'vite';
import { eventsIn } from '../lib/followlog.js';
import { logsOf } from './livelogs.js';

const NOW = Date.parse('2026-12-29T15:00:00Z');
const MINUTE = 60_000;

// The backend of the demo. turn reads a view for some ms, the clock going on by step,
// and gives its events.
async function demo(t, now = NOW) {
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now });
  const vite = await createServer({
    root: new URL('../..', import.meta.url).pathname,
    server: { middlewareMode: true, watch: null, ws: false },
    appType: 'custom',
    logLevel: 'error',
  });
  t.after(() => vite.close());
  const backend = await vite.ssrLoadModule('/src/demo/backend.js');
  const settled = () => new Promise((resolve) => setImmediate(resolve));
  const does = async (method, path, body) => {
    const answer = backend.handle(method, path, body);
    await settled();
    t.mock.timers.tick(200);
    const { status, data } = await answer;
    assert.ok(status < 300, `${path}: ${status} ${data.error}`);
    return data;
  };
  async function turn(path, { ms = 0, position = '', step = 200 } = {}) {
    const stop = new AbortController();
    const { status, body } = await backend.stream(`${path}/logs/live`, position ? { 'Last-Event-ID': position } : {}, stop.signal);
    assert.equal(status, 200);
    const read = eventsIn();
    const events = [];
    const all = (async () => { for await (const piece of body) events.push(...read(piece)); })();
    await settled();
    for (let past = 0; past < ms; past += step) {
      t.mock.timers.tick(step);
      await settled();
    }
    stop.abort();
    await all;
    return events;
  }
  const whole = async (name) => (await backend.download(`/api/containers/${name}/logs/download`)).data;
  return { does, turn, whole };
}

const linesOf = (events) => events.filter((e) => e.event === 'lines').flatMap((e) => e.data);
const marksOf = (events) => events.filter((e) => e.event === 'marker').map(({ data }) => [data.what, data.container, data.exit_code].filter((x) => x !== undefined).join(' '));
const skipped = (events) => events.filter((e) => e.event === 'skipped').map((e) => e.data.lines);
const films = (lines) => lines.flatMap(({ text }) => /Film (\d+),/.exec(text)?.[1] ?? []).map(Number);
const follow = (numbers) => numbers.every((n, i) => !i || n === numbers[i - 1] + 1);

// 100 ms before each of them writes.
for (const past of [14_900, 29_900]) {
  test(`two containers that write in turn both show, ${past} ms past the minute`, async (t) => {
    const { turn } = await demo(t, NOW + past);
    const lines = linesOf(await turn('/api/stacks/devices/services/probe', { ms: 200 }));
    assert.deepEqual([...new Set(lines.map((l) => l.container))].sort(), ['devices-probe-1', 'devices-probe-2']);
    for (const { container, at } of lines) {
      assert.equal((new Date(at).getTime() / 1000) % 30, container.endsWith('1') ? 15 : 0, `${container} at ${at}`);
    }
  });
}

test('no app begins its lines with its own name', async (t) => {
  const { turn } = await demo(t);
  for (const stack of ['media', 'monitoring', 'devices', 'backup', 'documents']) {
    const lines = linesOf(await turn(`/api/stacks/${stack}`));
    assert.ok(lines.length, stack);
    for (const { service, container, text } of lines) assert.ok(!text.startsWith(service) && !text.startsWith(container), text);
  }
});

test('the services of a stack answer each other', async (t) => {
  const { turn, does } = await demo(t);
  const lines = linesOf(await turn('/api/stacks/media', { ms: 10_000 }));
  const asked = lines.findLastIndex(({ service, text }) => service === 'jellyfin' && text.includes('StartIndex='));
  assert.equal(films(lines.slice(asked))[0], Number(/StartIndex=(\d+)/.exec(lines[asked].text)[1]) + 1);
  assert.ok(lines.every((line, i) => !i || line.at > lines[i - 1].at));
  assert.ok(follow(films(lines)));
  // Without Jellyfin, Jellyseerr has no answer.
  await does('POST', '/api/containers/jellyfin/stop');
  const alone = linesOf(await turn('/api/stacks/media', { ms: 6000 })).at(-1);
  assert.match(alone.text, /ECONNREFUSED/);
  assert.equal(alone.output, 'stderr');
});

test('two lines never have the same time, whatever the pace drawn at random', (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: NOW });
  // Jellyfin writes every five minutes and a hundredth of a millisecond: in the very
  // millisecond where Jellyseerr does.
  t.mock.method(Math, 'random', () => 0.5 + 0.01 / (4 * MINUTE));
  const upFor = (hours) => (NOW - hours * 60 * MINUTE) / 1000;
  const containers = [['jellyfin', 'jellyfin/jellyfin:10.11'], ['jellyseerr', 'fallenbagel/jellyseerr:2']]
    .map(([name, image]) => ({ name, service: name, stack: 'media', image, state: 'running', created: upFor(1) }));
  const logs = logsOf({ containers, restarted: {}, before: [], audit: [] }, () => false);
  const times = containers.flatMap((c) => logs.wholeLog(c).trim().split('\n').map((line) => line.split(' ')[0]));
  assert.ok(times.length > 5000);
  assert.equal(new Set(times).size, times.length);
});

test('a service that writes too much at once has lines skipped, and counted', async (t) => {
  const { turn, does, whole } = await demo(t);
  const events = await turn('/api/stacks/devices/services/probe', { ms: 30_000 });
  assert.deepEqual(skipped(events), [182, 182]);
  assert.deepEqual([...new Set(linesOf(events).map((l) => l.container))].sort(), ['devices-probe-1', 'devices-probe-2']);
  // The download has them all.
  const { text } = await whole('devices-probe-1');
  for (let host = 1; host <= 127; host++) assert.ok(text.includes(`192.168.1.${host}:443 `), String(host));
  // As many containers as the file says.
  const containers = async () => (await does('GET', '/api/stacks/devices/services')).services.find((s) => s.name === 'probe').containers.map((c) => c.name);
  const { compose } = await does('GET', '/api/stacks/devices');
  for (const n of [3, 1]) {
    await does('PUT', '/api/stacks/devices', { compose: compose.replace('replicas: 2', `replicas: ${n}`) });
    await does('POST', '/api/stacks/devices/deploy');
    assert.deepEqual(await containers(), ['devices-probe-1', 'devices-probe-2', 'devices-probe-3'].slice(0, n));
  }
});

test('the service that restarts in a loop goes on doing so, as its status says', async (t) => {
  const { turn, does } = await demo(t);
  const status = async () => (await does('GET', '/api/stacks/documents/services')).services.find((s) => s.name === 'scanner').containers[0].status;
  assert.equal(await status(), 'Restarting (1) 25 seconds ago');
  const events = await turn('/api/stacks/documents/services/scanner', { ms: 59_000 });
  assert.deepEqual(marksOf(events), ['stopped documents-scanner-1 1', 'started documents-scanner-1', 'stopped documents-scanner-1 1']);
  assert.match(linesOf(events).at(-1).text, /192\.168\.1\.35 does not answer/);
  assert.match(await status(), /^Restarting \(1\) 1\d seconds ago$/);
  assert.ok(linesOf(events).length > 200); // two hours of it, as the Alert says
});

test('a log that Docker does not keep is said so, alone and among others', async (t) => {
  const { turn, whole } = await demo(t);
  const alone = await turn('/api/containers/documents-database-1');
  assert.deepEqual([alone.map((e) => e.event), marksOf(alone)], [['marker'], ['unreadable documents-database-1']]);
  const all = await turn('/api/stacks/documents');
  assert.ok(marksOf(all).includes('unreadable documents-database-1'));
  assert.ok(linesOf(all).every((line) => line.service !== 'database'));
  assert.equal((await whole('documents-database-1')).code, 'unreadable');
});

test('the logs agree with the state of the containers and the audit log', async (t) => {
  const { turn, does } = await demo(t);
  const events = await turn('/api/containers/whoami');
  assert.deepEqual(marksOf(events), ['stopped whoami 0']);
  assert.equal(Date.parse(events.at(-1).data.at), NOW - 300 * MINUTE);
  assert.ok(linesOf(events).every((line) => Date.parse(line.at) < NOW - 300 * MINUTE));
  const [paperless] = linesOf(await turn('/api/stacks/documents/services/paperless'));
  assert.equal(Math.round((NOW - Date.parse(paperless.at)) / MINUTE), 296); // after the Update that failed
  await does('POST', '/api/containers/whoami/start');
  const own = linesOf(await turn('/api/containers/marineris')).map((line) => JSON.parse(line.text));
  assert.ok(own.some((line) => line.msg === 'audit' && line.action === 'login'));
  assert.deepEqual([own.at(-1).action, own.at(-1).target], ['container.start', 'whoami']);
});

test('a restart, a new container and an Update show in the view', async (t) => {
  const { turn, does } = await demo(t);
  const path = '/api/stacks/media/services/jellyfin';
  const after = async (action, { ms = 5000, view = path } = {}) => {
    const position = (await turn(view)).at(-1).id;
    await does('POST', action);
    return turn(view, { ms, position });
  };
  for (const [action, what] of [[`${path}/restart`, 'started'], [`${path}/recreate`, 'replaced'], ['/api/stacks/media/deploy', 'replaced'], [`${path}/update`, 'replaced']]) {
    const events = await after(action, { ms: 10_000 });
    assert.deepEqual(marksOf(events), ['stopped jellyfin 0', `${what} jellyfin`], action);
    assert.ok(linesOf(events).some((line) => line.text.includes('Jellyfin version: 10.11')), action);
  }
  // One that fails: its new image says why, and the one before comes back.
  const events = await after('/api/stacks/documents/services/paperless/update', { ms: 12_000, view: '/api/stacks/documents/services/paperless' });
  assert.equal(marksOf(events).filter((what) => what.startsWith('replaced')).length, 2);
  assert.ok(linesOf(events).some((line) => line.output === 'stderr' && line.text.includes('migrations failed')));
  assert.ok(marksOf(events).includes('stopped documents-paperless-1 1'));
});

test('a page left open keeps no more, and one hidden for days catches up at once', async (t) => {
  const { turn, whole } = await demo(t);
  const kept = async (name) => (await whole(name)).text.split('\n').length;
  let position = (await turn('/api/stacks/media')).at(-1).id;
  for (let minute = 0; minute < 60; minute++) {
    const events = await turn('/api/stacks/media', { ms: MINUTE, step: 1000, position });
    assert.deepEqual(skipped(events), []);
    position = events.at(-1).id;
  }
  assert.ok(await kept('jellyseerr') <= 11_001);
  t.mock.timers.setTime(Date.now() + 48 * 60 * MINUTE);
  const began = performance.now();
  const back = await turn('/api/stacks/media', { position });
  assert.ok(performance.now() - began < 2000);
  assert.deepEqual(skipped(back), [null]);
  assert.ok(linesOf(back).length <= 5000);
  assert.ok(await kept('devices-probe-1') <= 11_001);
});
