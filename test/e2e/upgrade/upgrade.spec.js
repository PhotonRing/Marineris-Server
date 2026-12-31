// Upgrades the running stack to this checkout, on the same data: the new images
// with the old compose file, which someone forgot to replace, then with the new
// one. Run by test/upgrade/run.sh.
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { DOMAIN, HELLO, PASSWORD, UI, autheliaSignIn, expect, openSignIn, owner, ownerAPI, test, waitServed } from '../stack/helpers.js';

const demo = fileURLToPath(new URL('../../../deploy/demo/demo.sh', import.meta.url));
const checkout = fileURLToPath(new URL('../../..', import.meta.url));
const OLD_DEPLOY = process.env.OLD_DEPLOY;
const docker = (...args) => execFileSync('docker', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'] }).trim();
const build = (tag, folder) => docker('build', '-q', ...(process.env.BUILD_ARGS || '').split(' ').filter(Boolean), '-t', tag, folder);
const start = (script) => execFileSync(script, ['up'], { stdio: ['ignore', 'ignore', 'inherit'], env: { ...process.env, SKIP_BUILD: '1' } });

// A stack whose image has an Update: an older public image under the name of a
// newer one, which the registry still gives.
const STACK = 'upgrade-app';
const OLDER = 'busybox:1.36.1';
const NAME = 'busybox:1.37.0';
const compose = `services:\n  app:\n    image: ${NAME}\n    command: [sleep, infinity]\n    stop_grace_period: 1s\n`;
// A stack with mounts in the long syntax and every way of writing one: the new
// version reads them, and leaves the file and the containers alone.
const MOUNTS = 'upgrade-mounts';
const mountsCompose = `# Written by hand.
services:
  app:
    image: ${OLDER}
    command: [sleep, infinity]
    stop_grace_period: 1s
    volumes:
      - type: volume   # the data
        source: data
        target: /data
        volume: {nocopy: true}
      - {type: bind, source: ./conf, target: /conf, read_only: true, bind: {create_host_path: true}}
      - type: tmpfs
        target: /scratch
        tmpfs: {size: 67108864, mode: 0o1770}
      - "options:/options:ro"
      - /cache
    tmpfs: /run:size=16m
volumes:
  data:
  options:
    driver_opts: {type: tmpfs, device: tmpfs, o: "size=1m,uid=1000"}
`;
const mountsContainers = () => docker('ps', '-a', '--no-trunc', '--format', '{{.ID}} {{.State}}', '--filter', `label=com.docker.compose.project=${MOUNTS}`);
// It ended with an error before the upgrade: the new version has nothing to add.
const ENDED = 'upgrade-ended';
const runs = () => docker('inspect', '-f', '{{.Image}}', docker('ps', '-q', '--filter', `label=com.docker.compose.project=${STACK}`));

const image = () => execFileSync('docker', ['inspect', '-f', '{{.Image}}', 'marineris'], { encoding: 'utf8' }).trim();

// What a route is, in the fields every version has.
const routes = async (call) => (await call('GET', '/api/routes'))
  .map(({ name, host, kind, auth, enabled }) => ({ name, host, kind, auth, enabled }));

// The computer's own images get their names back.
const own = {};
test.beforeAll(() => {
  for (const name of [OLDER, NAME]) {
    own[name] = docker('images', '-q', '--no-trunc', name);
    // Marineris deletes an image it replaced once it has no name.
    if (own[name]) docker('tag', own[name], `marineris-upgrade-kept:${name.split(':')[1]}`);
  }
  docker('create', '--name', ENDED, '--network', 'none', '--entrypoint', 'sh', 'marineris-caddy:demo', '-c', 'exit 1');
  docker('start', ENDED);
  docker('pull', '-q', OLDER);
  docker('tag', OLDER, NAME);
});
test.afterAll(() => {
  if (docker('ps', '-aq', '--filter', `name=^${ENDED}$`)) docker('rm', '-f', ENDED);
  for (const stack of [STACK, MOUNTS]) {
    const left = docker('ps', '-aq', '--filter', `label=com.docker.compose.project=${stack}`);
    if (left) docker('rm', '-f', '-v', ...left.split('\n'));
    if (docker('network', 'ls', '-q', '--filter', `name=^${stack}_default$`)) docker('network', 'rm', `${stack}_default`);
    const volumes = docker('volume', 'ls', '-q', '--filter', `label=com.docker.compose.project=${stack}`);
    if (volumes) docker('volume', 'rm', ...volumes.split('\n'));
  }
  for (const name of [OLDER, NAME]) {
    if (own[name]) {
      docker('tag', own[name], name);
      docker('rmi', `marineris-upgrade-kept:${name.split(':')[1]}`);
    } else if (docker('images', '-q', name)) docker('rmi', name);
  }
});

test('an upgrade keeps the routes, the settings and the open sessions', async ({ browser }) => {
  test.setTimeout(20 * 60_000); // it builds the images, and starts the stack twice
  let { ctx, call } = await ownerAPI();
  for (const [name, auth] of [['hello', 'authelia'], ['open', 'none']]) {
    await call('POST', '/api/routes', { name, host: `${name}.${DOMAIN}`, kind: 'container', target: { container: 'demo-hello', port: 80 }, auth, enabled: true });
  }
  const page = await (await browser.newContext()).newPage();
  await openSignIn(page, UI);
  await autheliaSignIn(page, 'admin', PASSWORD, owner.secret);
  await expect(page.getByRole('button', { name: 'Log out' })).toBeVisible();
  // After the sign-in: a new container makes Chromium drop what it sends.
  await call('POST', '/api/stacks', { name: STACK, compose });
  await call('POST', `/api/stacks/${STACK}/deploy`);
  const older = runs();
  await call('POST', '/api/stacks', { name: MOUNTS, compose: mountsCompose });
  await call('POST', `/api/stacks/${MOUNTS}/deploy`);
  const mounted = mountsContainers();
  expect(mounted).toMatch(/^[0-9a-f]{64} running$/);
  // From 0.2.10 on, the older version already tells of the container that ended.
  const told = await call('GET', '/api/alerts').then(() => [`The container "${ENDED}" stopped by itself, with exit code 1.`], (e) => {
    if (!/HTTP 404/.test(e.message)) throw e;
    return [];
  });
  const before = { image: image(), routes: await routes(call), settings: await call('GET', '/api/settings') };
  await ctx.dispose();

  // The new images alone.
  build('marineris:demo', checkout);
  build('marineris-caddy:demo', `${checkout}/deploy/caddy`);
  start(`${OLD_DEPLOY}/demo/demo.sh`);
  const upgraded = Date.now();
  expect(image()).not.toBe(before.image);
  ({ ctx, call } = await ownerAPI());
  // The check is on, and nothing is automatic.
  expect(await call('GET', '/api/settings')).toMatchObject({ update_check_enabled: true });
  const app = async () => {
    const summary = await call('GET', `/api/stacks/${STACK}/services`);
    return { problem: summary.update_problem, update: summary.update, automatic: summary.services.map((s) => s.automatic) };
  };
  expect((await app()).automatic).toEqual([false]);
  // The mounts are read, the file is the same to the byte, and so is the container.
  const mountsAreKept = async () => {
    expect((await call('GET', `/api/stacks/${MOUNTS}`)).compose).toBe(mountsCompose);
    expect(mountsContainers()).toBe(mounted);
  };
  const { services: [reader], volume_changes: changes } = await call('GET', `/api/stacks/${MOUNTS}/services`);
  expect(reader.mounts.map((m) => [m.type, m.target, m.editable])).toEqual([
    ['volume', '/data', false], ['bind', '/conf', false], ['tmpfs', '/scratch', true], ['volume', '/options', true], ['volume', '/cache', true], ['tmpfs', '/run', true],
  ]);
  expect(changes ?? []).toEqual([]);
  await mountsAreKept();
  // From 0.2.8 on, the old file lets images be tagged and deleted by their ID.
  if (!readFileSync(`${OLD_DEPLOY}/compose.yml`, 'utf8').includes('images/sha256:')) {
    expect((await app()).problem).toBe('old_compose');
    await expect(call('POST', `/api/stacks/${STACK}/update`)).rejects.toThrow(/HTTP 409.*old_compose/);
    expect((await call('GET', '/api/overview')).suggestions.map((a) => a.code)).toContain('old_compose');
  }
  expect((await app()).update).toBeNull();
  expect(runs()).toBe(older);
  // The measurements start, and need nothing of the new file.
  const known = async (path, ...figures) => {
    const measured = await call('GET', `${path}?period=1h`);
    return figures.filter((f) => (f === 'in' ? measured.network.in : measured[f]).current !== null);
  };
  for (const path of ['/api/measurements/server', `/api/stacks/${STACK}/services/app/measurements`, '/api/containers/marineris/measurements']) {
    await expect.poll(() => known(path, 'cpu', 'memory', 'in'), { message: path, timeout: 60_000 }).toEqual(['cpu', 'memory', 'in']);
  }
  expect((await call('GET', '/api/measurements/server?period=1h')).network.container_only).toBe(false);
  // Nothing else is wrong: no other Alert opened, in the time the slowest one
  // takes (two minutes, then a round), nor closed since.
  const alerts = async () => [...(await call('GET', '/api/alerts')).alerts, ...(await call('GET', '/api/alerts/history')).alerts].map((a) => a.message);
  await new Promise((done) => setTimeout(done, upgraded + 150_000 - Date.now()));
  expect(await alerts()).toEqual(told);
  await ctx.dispose();

  // The new compose file too.
  start(demo);
  ({ ctx, call } = await ownerAPI());
  await expect.poll(async () => (await app()).problem).toBeUndefined();
  expect(await app()).toMatchObject({ update: null, automatic: [false] });
  expect(runs()).toBe(older);
  await mountsAreKept();
  // "Apply changes" finds nothing to replace either.
  await call('POST', `/api/stacks/${MOUNTS}/deploy`);
  await mountsAreKept();
  await call('POST', `/api/stacks/${STACK}/update`);
  await expect.poll(async () => (await app()).update.outcome, { timeout: 5 * 60_000 }).toBe('updated');
  expect(runs()).not.toBe(older);
  expect(await alerts()).toEqual(told);
  expect(await routes(call)).toEqual(before.routes);
  // Settings may be added, not changed.
  expect(await call('GET', '/api/settings')).toMatchObject(before.settings);
  await ctx.dispose();
  const greets = (name) => async (p) => (await p.locator('body').textContent()).includes(`Signed in as: ${name}`);
  await waitServed(page, HELLO, greets('admin'));
  await waitServed(page, `https://open.${DOMAIN}/`, greets(''));
  await waitServed(page, `${UI}/hub`, (p) => p.getByRole('button', { name: 'Log out' }).waitFor({ timeout: 10_000 }).then(() => true, () => false));
  await page.context().close();
});
