// The Alerts of the demo, and what they must agree with.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createServer } from 'vite';

const NOW = Date.parse('2026-12-29T15:00:00Z');
const MINUTE = 60000;

// The backend of the demo at a fixed time: get and post fail on a refusal.
async function demo(t, now = NOW) {
  t.mock.timers.enable({ apis: ['Date'], now });
  const vite = await createServer({
    root: new URL('../..', import.meta.url).pathname,
    server: { middlewareMode: true, watch: null, ws: false },
    appType: 'custom',
    logLevel: 'error',
  });
  t.after(() => vite.close());
  const { handle } = await vite.ssrLoadModule('/src/demo/backend.js');
  const done = async (...args) => {
    const { status, data } = await handle(...args);
    assert.ok(status < 300, `${args.slice(0, 2).join(' ')}: ${status} ${data.error}`);
    return data;
  };
  const get = (path) => done('GET', path);
  await done('POST', '/api/auth/reauth');
  return {
    handle, get,
    post: (path, body = {}) => done('POST', path, body),
    set: (change) => done('PUT', '/api/alerts/settings', change),
    open: async () => (await get('/api/alerts')).alerts,
    find: async (text) => (await get('/api/alerts')).alerts.find((a) => a.message.includes(text)),
    past: async () => (await get('/api/alerts/history?page=1')).alerts,
    bell: async () => (await get('/api/auth/session')).open_alerts,
  };
}

test('the demo opens with Alerts of both levels, one of them muted', async (t) => {
  const { get, open, bell } = await demo(t);
  const alerts = await open();
  assert.deepEqual(alerts.map((a) => [a.level, a.message, a.link, !!a.muted_by]), [
    ['critical', 'The service "scanner" of "documents" restarts in a loop. It last ended with exit code 1.', '/stacks/documents', false],
    ['warning', 'The Authelia Override is suspended: Authelia runs without it.', '/proxy', false],
    ['warning', 'The last Automatic update of the stack documents failed.', '/stacks/documents', false],
    ['warning', 'The disk "Backup" is 91 % full.', '/dashboard', true],
  ]);
  assert.deepEqual(await bell(), { count: 3, critical: 1 });
  const overview = await get('/api/overview');
  assert.deepEqual(overview.alerts, alerts);
  assert.equal(overview.suggestions.length, 2);
});

test('the Alerts agree with the graphs, the configuration and the certificates', async (t) => {
  // At any hour: the backup of the night moves the disk.
  for (const hour of [0, 3, 4, 9, 15, 23]) {
    await t.test(`at ${hour}:40`, async (t) => {
      const now = new Date(2026, 11, 29, hour, 40).getTime();
      const { get, find, past } = await demo(t, now);
      const near = (at, other, minutes) => assert.ok(Math.abs(Date.parse(at) - Date.parse(other)) <= minutes * MINUTE, `${at}, ${other}`);

      const [disk, server] = [await find('Backup'), await get('/api/measurements/server?period=7d')];
      const { used, total } = server.disks.find((d) => d.name === 'Backup');
      assert.equal(disk.message, `The disk "Backup" is ${Math.floor((100 * used.current) / total)} % full.`);
      const crossed = used.values.findIndex((v) => v >= 0.9 * total);
      near(disk.opened_at, new Date(Date.parse(used.start) + crossed * used.step * 1000).toISOString(), 60);
      assert.ok(disk.muted_at > disk.opened_at && Date.parse(disk.muted_at) < now);

      const scanner = await get('/api/stacks/documents/services/scanner/measurements?period=24h');
      const last = scanner.cpu.values.findLastIndex((v) => v !== null);
      assert.equal(scanner.cpu.current, null);
      near((await find('scanner')).opened_at, new Date(Date.parse(scanner.cpu.start) + last * scanner.cpu.step * 1000).toISOString(), 10);

      const [startup] = await get('/api/config/components/authelia/history');
      assert.equal((await find('Override')).opened_at, startup.created_at);

      const closed = await past();
      const certificates = await get('/api/certificates');
      assert.ok(certificates.every((c) => c.ok && !c.late && c.days_left >= 30 && c.days_left < 90));
      const renewed = closed.find((a) => a.type === 'certificate_late');
      const served = certificates.filter((c) => c.dns_names.toSorted().join(', ') === renewed.subject);
      assert.ok(served.length > 1);
      for (const c of served) near(c.not_before, renewed.closed_at, 60);
      const plex = (await get('/api/measurements/services?period=7d')).services.find((s) => s.name === 'plex');
      assert.ok(plex && !plex.running && closed.some((a) => a.subject === 'plex of media'));

      // The last closed first, within the 90 days that are kept.
      assert.deepEqual(closed.map((a) => a.closed_at), closed.map((a) => a.closed_at).toSorted().reverse());
      for (const a of closed) assert.ok(a.opened_at < a.closed_at && Date.parse(a.closed_at) < now && Date.parse(a.closed_at) > now - 90 * 1440 * MINUTE);
      assert.equal(new Set(closed.map((a) => a.id)).size, closed.length);
      assert.equal(closed.find((a) => a.subject === 'wiki').link, ''); // a deleted stack
    });
  }
});

test('the Automatic updates of the history failed at the time of the daily check', async (t) => {
  for (const day of ['2026-12-29T15:00:00Z', '2026-04-10T02:30:00Z']) {
    await t.test(day, async (t) => {
      const { get, past } = await demo(t, Date.parse(day));
      const { update_check_time: time, update_check_zone: timeZone } = await get('/api/settings');
      const failed = (await past()).filter((a) => a.type === 'automatic_update_failed');
      assert.equal(failed.length, 2);
      for (const a of failed) assert.equal(new Date(a.opened_at).toLocaleTimeString('sv', { timeZone }).slice(0, 4), time.slice(0, 4));
    });
  }
});

// Recorded by TestGoldenAlertTypes (internal/api).
test('the settings offer the types and thresholds of the server, in its words', async (t) => {
  const { get } = await demo(t);
  const { types, percent_limits } = await get('/api/alerts/settings');
  assert.deepEqual({ types, percent_limits }, JSON.parse(readFileSync(new URL('../../../internal/api/testdata/alert_types.golden.json', import.meta.url), 'utf8')));
});

test('a service that restarts in a loop is starting, never stopped', async (t) => {
  const { get, post } = await demo(t);
  const states = async () => {
    const { state, services } = await get('/api/stacks/documents/services');
    return [state, services.find((s) => s.name === 'scanner').state];
  };
  assert.deepEqual(await states(), ['starting', 'starting']);
  await post('/api/stacks/documents/services/scanner/stop');
  assert.deepEqual(await states(), ['partial', 'stopped']);
});

test('a stack has the mark of its Alerts, in the list and on its page', async (t) => {
  const { get, post } = await demo(t);
  const page = (name) => get(`/api/stacks/${name}/services`);
  const listed = async () => (await get('/api/stacks')).filter((s) => s.alerts).map((s) => [s.name, s.alerts]);
  const mark = { level: 'critical', count: 2 };
  assert.deepEqual(await listed(), [['documents', mark]]);
  assert.deepEqual((await page('documents')).alerts, mark);
  assert.equal((await page('media')).alerts, undefined);
  await post('/api/stacks/documents/services/scanner/stop');
  assert.deepEqual(await listed(), [['documents', { level: 'warning', count: 1 }]]);
  await post('/api/stacks/documents/automatic-failure/close', { started_at: (await page('documents')).automatic_failure.started_at });
  assert.deepEqual(await listed(), []);
});

test('an Alert is muted, unmuted and closed by hand, and joins the history', async (t) => {
  const { handle, get, post, find, past, bell } = await demo(t);
  const act = (a, action, body) => handle('POST', `/api/alerts/${encodeURIComponent(a.id)}/${action}`, body);
  const override = await find('Override');
  assert.equal((await act(override, 'mute')).status, 200);
  assert.deepEqual([(await find('Override')).muted_by, (await bell()).count], ['admin', 2]);
  assert.deepEqual((await get('/api/audit'))[0].target, 'Override suspended: Authelia');
  await act(override, 'unmute');
  assert.deepEqual([(await find('Override')).muted_by, (await bell()).count], [undefined, 3]);
  assert.equal((await act(override, 'close', {})).status, 409);

  const failure = await find('Automatic update');
  const { length } = await past();
  await post(`/api/alerts/${failure.id}/close`, { started_at: failure.update.started_at });
  const after = await past();
  assert.deepEqual([after.length, after[0].subject, after[0].why, after[0].closed_by], [length + 1, 'documents', 'by_hand', 'admin']);
  assert.equal((await act(failure, 'mute')).status, 404);
});

test('the Alert of a service closes once it has run for five minutes, or is stopped', async (t) => {
  const { post, find, past } = await demo(t);
  await post('/api/stacks/documents/services/scanner/restart');
  assert.ok(await find('scanner'));
  t.mock.timers.setTime(NOW + 4 * MINUTE);
  assert.ok(await find('scanner'));
  t.mock.timers.setTime(NOW + 6 * MINUTE);
  assert.equal(await find('scanner'), undefined);
  const [last] = await past();
  assert.deepEqual([last.title, last.subject, last.why, last.link], ['Service restarting in a loop', 'scanner of documents', 'ended', '/stacks/documents']);
});

test('the Alerts follow the settings, and what is repaired', async (t) => {
  const { handle, set, find, past } = await demo(t);
  const why = async () => (await past())[0].why;
  // Within two points of the threshold, the Alert stays.
  await set({ disk_percent: 92 });
  assert.ok(await find('Backup'));
  await set({ disk_percent: 95 });
  assert.equal(await find('Backup'), undefined);
  assert.equal(await why(), 'ended');
  await set({ disk_percent: 92 });
  assert.equal(await find('Backup'), undefined);
  await set({ disk_percent: 90 });
  const disk = await find('Backup');
  assert.deepEqual([disk.opened_at, disk.muted_by], [new Date(NOW).toISOString(), undefined]);

  await set({ left_out: ['documents/scanner'] });
  assert.deepEqual([await find('scanner'), await why()], [undefined, 'left_out']);
  await set({ types: { automatic_update_failed: false } });
  assert.deepEqual([await find('Automatic update'), await why()], [undefined, 'type_off']);
  await handle('DELETE', '/api/config/overrides/authelia');
  assert.deepEqual([await find('Override'), await why()], [undefined, 'ended']);
});

test('the Alerts follow a renamed stack, and keep the name of a deleted one', async (t) => {
  const { handle, post, find, past } = await demo(t);
  const { id } = await find('scanner');
  await post('/api/stacks/documents/rename', { name: 'papers' });
  assert.deepEqual([(await find('"scanner" of "papers"')).id, (await find('stack papers')).link], [id, '/stacks/papers']);
  await handle('DELETE', '/api/stacks/papers');
  assert.equal(await find('papers'), undefined);
  const ofPapers = (await past()).filter((a) => a.subject.includes('papers'));
  assert.deepEqual(ofPapers.map((a) => [a.why, a.link]), [['ended', ''], ['ended', '']]);
});

test('the Alert of a service leads to its logs, and follows a renamed stack', async (t) => {
  const { post, open } = await demo(t);
  const logs = async () => (await open()).filter((a) => a.logs).map((a) => [a.message.split('"')[1], a.logs]);
  assert.deepEqual(await logs(), [['scanner', '/stacks/documents/services/scanner/logs']]);
  await post('/api/stacks/documents/rename', { name: 'papers' });
  assert.deepEqual(await logs(), [['scanner', '/stacks/papers/services/scanner/logs']]);
});

test('two webhooks, of which one is not used, and a test that works', async (t) => {
  const { get, post } = await demo(t);
  const list = async () => (await get('/api/webhooks')).webhooks;
  assert.deepEqual((await list()).map((w) => [w.name, w.format, w.used]), [['Family Discord', 'discord', false], ['Mobile', 'ntfy', true]]);
  const { critical_to: critical, warning_to: warnings } = await get('/api/alerts/settings');
  assert.deepEqual([critical, warnings], [['email', 'webhook:1'], ['webhook:1']]);
  for (const w of await list()) assert.equal((await post(`/api/webhooks/${w.id}/test`)).ok, true);
  for (const w of await list()) assert.equal(w.last_success_at, new Date(NOW).toISOString());
});
