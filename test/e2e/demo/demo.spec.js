import fs from 'node:fs';
import { test, expect } from '@playwright/test';
import { newestVersion } from '../../../web/scripts/changelog-version.js';
import { call, watch } from './helpers.js';

test('every page of the demo renders, signed in, with sample data', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./');
  await expect(page.getByRole('note')).toContainText('Demo');
  await expect(page.getByRole('heading', { level: 2, name: 'Marineris' })).toBeVisible();
  await expect(page.getByText('Jellyfin')).toBeVisible();
  for (const name of ['Dashboard', 'Containers', 'Stacks', 'Volumes & networks', 'Routes', 'OIDC clients', 'Domains & certificates', 'DNS profiles', 'CrowdSec', 'Proxy & SSO', 'Audit log', 'Settings', 'Account']) {
    await page.getByRole('link', { name, exact: true }).click();
    await expect(page.getByRole('heading', { level: 1, name })).toBeVisible();
    expect(page.url()).toContain('/Marineris-Server/#/');
  }
  // A deep link works after a reload (the path lives in the fragment).
  await page.reload();
  await expect(page.getByRole('heading', { level: 1, name: 'Account' })).toBeVisible();
  expect(problems).toEqual([]);
});

test('the dashboard shows the newest released version', async ({ page }) => {
  const version = newestVersion(fs.readFileSync(new URL('../../../CHANGELOG.md', import.meta.url), 'utf8'));
  await page.goto('./#/dashboard');
  await expect(page.getByText(`Marineris ${version} (demo)`)).toBeVisible();
  await page.goto('./#/containers');
  await expect(page.getByText(`ghcr.io/photonring/marineris:${version}`, { exact: true })).toBeVisible();
});

test('the forms say which characters a title cannot have, before saving', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/settings');
  const title = page.getByLabel('Hub title');
  await title.fill('Home: example.com');
  await expect(page.getByText('Must not contain ":"; allowed: letters')).toBeVisible();
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(title).toBeFocused();
  await expect(page.getByText('Settings saved and applied')).toHaveCount(0);
  await title.fill('Home example.com');
  await expect(page.getByText('Must not have a dot between two letters, digits or emoji')).toBeVisible();
  // A phone's emoji carries an invisible variation selector: no error.
  await title.fill('\u2764\ufe0f Home');
  await expect(title).toHaveAttribute('aria-invalid', 'false');
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByText('Settings saved and applied')).toBeVisible();
  await expect(title).toHaveValue('\u2764 Home');

  await page.getByLabel('Name', { exact: true }).fill('me@mars');
  await expect(page.getByText('Must not contain "@"; allowed: letters')).toBeVisible();

  await page.goto('./#/routes');
  await page.getByRole('button', { name: 'Edit' }).first().click();
  await page.getByLabel('Subtitle').fill('Films\u200b');
  await expect(page.getByText('Must not contain control or invisible characters (U+200B)')).toBeVisible();
  expect(problems).toEqual([]);
});

test('a route can be published and shows on the hub', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/routes');
  await page.getByRole('button', { name: 'New route' }).click();
  await page.getByLabel('Container', { exact: true }).selectOption('whoami');
  await page.getByLabel('Subdomain').fill('whoami');
  await page.getByLabel('Name', { exact: true }).fill('whoami');
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByRole('cell', { name: /whoami\.mars\.example/ })).toBeVisible();
  // A second route with the same name is refused, like on a real server.
  await page.getByRole('button', { name: 'New route' }).click();
  await page.getByLabel('Container', { exact: true }).selectOption('jellyfin');
  await page.getByLabel('Subdomain').fill('films');
  await page.getByLabel('Name', { exact: true }).fill('whoami');
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByText(/already exists/)).toBeVisible();
  await page.getByRole('button', { name: 'Cancel' }).click();
  // The new app is on the hub, and the change is in the configuration history.
  await page.getByRole('link', { name: 'Hub', exact: true }).click();
  await expect(page.getByRole('link', { name: /^whoami/ })).toHaveAttribute('href', 'https://whoami.mars.example/');
  await page.getByRole('link', { name: 'Proxy & SSO', exact: true }).click();
  await expect(page.getByRole('cell', { name: 'whoami.mars.example', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'History', exact: true }).click();
  await expect(page.getByText('route whoami added').first()).toBeVisible();
  expect(problems).toEqual([]);
});

test('the route form hides an app from the Hub, and keeps one shown to everyone', async ({ page }) => {
  const problems = watch(page);
  const dialog = page.getByRole('dialog').filter({ hasText: 'Edit route' });
  const shown = dialog.getByLabel('Show this app on the Hub');
  const change = async (edit) => {
    await page.goto('./#/routes');
    await page.getByRole('row', { name: /docs\.valles\.example/ }).getByRole('button', { name: 'Edit' }).click();
    await edit();
    await dialog.getByRole('button', { name: 'Save & apply' }).click();
    await expect(dialog).toHaveCount(0);
  };
  // What the audit log says of the route's Hub visibility, newest first.
  const audited = async (...want) => {
    await page.goto('./#/audit');
    await expect(page.getByRole('row', { name: /route\.update/ }).first()).toBeVisible();
    const rows = page.getByRole('row', { name: /route\.hub_visibility/ });
    await expect(rows).toHaveCount(want.length);
    for (const [i, text] of want.entries()) await expect(rows.nth(i)).toContainText(text);
  };
  // Shown to everyone in the sample data: another change leaves it so.
  await change(() => dialog.getByLabel('Subtitle').fill('Everything about it'));
  await audited();
  await change(async () => {
    await expect(shown).toBeChecked();
    await dialog.getByRole('radio', { name: 'Signed-in' }).check();
  });
  await audited('from everyone to Users');
  // Public again: not announced again by itself.
  await change(() => dialog.getByRole('radio', { name: 'Public' }).check());
  await audited('from everyone to Users');
  await change(() => shown.uncheck());
  await audited('from Users to no one', 'from everyone to Users');
  await page.goto('./#/hub');
  await expect(page.getByRole('link', { name: /^Jellyfin/ })).toBeVisible();
  await expect(page.getByRole('link', { name: /^Documentation/ })).toHaveCount(0);
  await change(async () => {
    await expect(shown).not.toBeChecked();
    await shown.check();
  });
  await audited('from no one to Users', 'from Users to no one', 'from everyone to Users');
  expect(problems).toEqual([]);
});

test('the Proxy & SSO page lists the anchors, and a new route gets its own', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/routes');
  await page.getByRole('button', { name: 'New route' }).click();
  await page.getByLabel('Container', { exact: true }).selectOption('whoami');
  await page.getByLabel('Subdomain').fill('whoami');
  await page.getByLabel('Name', { exact: true }).fill('whoami');
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByRole('cell', { name: /whoami\.mars\.example/ })).toBeVisible();
  await page.getByRole('link', { name: 'Proxy & SSO', exact: true }).click();
  const anchors = page.getByRole('region', { name: 'Anchors' });
  for (const id of ['site:media.mars.example', 'site:whoami.mars.example', 'server:edge', 'server:probe', 'app:http', 'app:tls', 'app:crowdsec']) {
    await expect(anchors.getByRole('cell', { name: id, exact: true })).toBeVisible();
  }
  await expect(anchors.getByRole('row', { name: /site:media\.mars\.example/ })).toContainText('jellyfin · media.mars.example');
  await expect(anchors.getByRole('row', { name: /authelia-portal/ })).toContainText('reserved');
  expect(problems).toEqual([]);
});

test('a route Restricted to Users and Groups: the routes list, the picker and the overview', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/routes');
  // Jellyfin is Restricted to the family Group (and the admins).
  const jellyfin = page.getByRole('row', { name: /media\.mars\.example/ });
  await expect(jellyfin.getByText('Restricted', { exact: true })).toBeVisible();
  await expect(jellyfin.getByText('admins, family')).toBeVisible();
  // The NAS mixes a Group and a User.
  await expect(page.getByRole('row', { name: /nas\.mars\.example/ }).getByText('admins, lea')).toBeVisible();
  // A new route Restricted to friends plus Léa through the picker; with no one, it is refused.
  await page.getByRole('button', { name: 'New route' }).click();
  await page.getByLabel('Container', { exact: true }).selectOption('whoami');
  await page.getByLabel('Subdomain').fill('friends');
  await page.getByLabel('Name', { exact: true }).fill('friends-app');
  await page.getByRole('radio', { name: 'Restricted' }).check();
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByText(/admits at least one User or Group/)).toBeVisible();
  const allow = page.getByRole('group', { name: 'Allow-list' });
  await expect(allow.getByRole('listitem')).toHaveCount(0);
  // Users and Groups in one searchable list, told apart.
  const search = allow.getByRole('combobox', { name: 'Allow-list' });
  await search.fill('fri');
  await expect(allow.getByRole('option')).toHaveCount(1);
  await allow.getByRole('option', { name: 'Group friends' }).click();
  await search.fill('lea');
  await allow.getByRole('option', { name: /^User Léa/ }).click();
  await page.getByRole('button', { name: 'Save & apply' }).click();
  const row = page.getByRole('row', { name: /friends\.mars\.example/ });
  await expect(row.getByText('friends, lea')).toBeVisible();
  // Editing it shows the same picks.
  await row.getByRole('button', { name: 'Edit' }).click();
  await expect(allow.getByRole('button', { name: 'Remove friends' })).toBeVisible();
  await expect(allow.getByRole('button', { name: /^Remove Léa/ })).toBeVisible();
  await expect(allow.getByRole('button', { name: 'Remove admins' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Cancel' }).click();
  // The Proxy & SSO overview says who may open it.
  await page.getByRole('link', { name: 'Proxy & SSO', exact: true }).click();
  await expect(page.getByRole('row', { name: /friends\.mars\.example/ }).getByText('Restricted to friends, lea')).toBeVisible();
  await expect(page.getByRole('row', { name: /status\.mars\.example/ }).getByText('Signed-in (any User, two factors)')).toBeVisible();
  expect(problems).toEqual([]);
});

test('the Allow-list picker works with the keyboard alone', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/routes');
  await page.getByRole('button', { name: 'New route' }).click();
  await page.getByRole('radio', { name: 'Restricted' }).check();
  const allow = page.getByRole('group', { name: 'Allow-list' });
  const search = allow.getByRole('combobox', { name: 'Allow-list' });
  await search.focus();
  // Down opens the list on its first option, Enter chooses it: Groups come first.
  await search.press('ArrowDown');
  await expect(search).toHaveAttribute('aria-expanded', 'true');
  await expect(allow.getByRole('option').first()).toHaveClass(/active/);
  await search.press('Enter');
  await expect(allow.getByRole('listitem')).toHaveCount(1);
  await expect(allow.getByRole('option').first()).toHaveAttribute('aria-selected', 'true');
  // Typing filters; Enter chooses the match; Backspace in the empty field removes the last chip.
  await search.pressSequentially('lé');
  await search.press('Enter');
  await expect(allow.getByRole('button', { name: /^Remove Léa/ })).toBeVisible();
  await search.press('Backspace');
  await expect(allow.getByRole('button', { name: /^Remove Léa/ })).toHaveCount(0);
  await expect(allow.getByRole('listitem')).toHaveCount(1);
  // Nothing matches: the list says so.
  await search.fill('zzz');
  await expect(allow.getByText('No match')).toBeVisible();
  // Escape closes the list, not the dialog.
  await search.press('Escape');
  await expect(search).toHaveAttribute('aria-expanded', 'false');
  await expect(page.getByRole('dialog')).toBeVisible();
  // With the list closed, Escape closes the dialog as usual.
  await search.press('Escape');
  await expect(page.getByRole('dialog')).toBeHidden();
  expect(problems).toEqual([]);
});

test("a Group's members, a User's Groups and an invitation's Groups through the searchable picker", async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/groups');
  const card = (name) => page.locator('.card', { has: page.getByRole('heading', { name, exact: true }) });
  // Léa joins friends at once; her chip links to her page.
  const members = card('friends').getByRole('combobox', { name: 'Members of friends' });
  await members.fill('lé');
  await members.press('Enter');
  await expect(card('friends').getByRole('link', { name: 'Léa' })).toBeVisible();
  // The Owner stays in admins: no way to remove them here.
  await expect(card('admins built-in').getByRole('link', { name: 'admin', exact: true })).toBeVisible();
  await expect(card('admins built-in').getByRole('button', { name: 'Remove admin from admins' })).toHaveCount(0);
  // Léa's page shows friends among her Groups; she leaves family there.
  await page.goto('./#/users/2');
  const groups = page.getByRole('combobox', { name: 'Groups', exact: true });
  await expect(page.getByRole('button', { name: 'Remove friends' })).toBeVisible();
  await page.getByRole('button', { name: 'Remove family' }).click();
  await page.getByRole('button', { name: 'Save Groups' }).click();
  await expect(page.getByRole('button', { name: 'Remove family' })).toHaveCount(0);
  await groups.fill('fam');
  await groups.press('Enter');
  await expect(page.getByRole('button', { name: 'Remove family' })).toBeVisible();
  // Back on the Groups page, removing her from friends works from her chip.
  await page.goto('./#/groups');
  await card('friends').getByRole('button', { name: 'Remove lea from friends' }).click();
  await expect(card('friends').getByRole('link', { name: 'Léa' })).toHaveCount(0);
  // An invitation picks its Groups the same way.
  await page.goto('./#/users');
  await page.getByRole('button', { name: 'Invite someone' }).click();
  const invite = page.getByRole('dialog').getByRole('combobox', { name: 'Groups', exact: true });
  await invite.fill('fri');
  await invite.press('Enter');
  await expect(page.getByRole('dialog').getByRole('button', { name: 'Remove friends' })).toBeVisible();
  expect(problems).toEqual([]);
});

test("Allow-lists on Group and User pages; a Group's deletion can leave a route's Allow-list empty", async ({ page }) => {
  const problems = watch(page);
  // Léa's page: the NAS lists her directly, Jellyfin through family.
  await page.goto('./#/users/2');
  const restricted = page.locator('.card', { has: page.getByRole('heading', { name: 'Restricted routes' }) });
  await expect(restricted.locator('p', { hasText: 'nas' })).toContainText('directly');
  await expect(restricted.locator('p', { hasText: 'jellyfin' })).toContainText('through family');
  // A route Restricted to friends alone.
  await page.goto('./#/routes');
  await page.getByRole('button', { name: 'New route' }).click();
  await page.getByLabel('Container', { exact: true }).selectOption('whoami');
  await page.getByLabel('Subdomain').fill('pals');
  await page.getByLabel('Name', { exact: true }).fill('pals-app');
  await page.getByRole('radio', { name: 'Restricted' }).check();
  await page.getByRole('combobox', { name: 'Allow-list' }).fill('friends');
  await page.getByRole('option', { name: 'Group friends' }).click();
  await page.getByRole('button', { name: 'Save & apply' }).click();
  const row = page.getByRole('row', { name: /pals\.mars\.example/ });
  await expect(row.getByText('friends', { exact: true })).toBeVisible();
  // The Groups page tells which routes allow each Group.
  await page.getByRole('link', { name: 'Groups', exact: true }).click();
  const card = (name) => page.locator('.card', { has: page.getByRole('heading', { name, exact: true }) });
  await expect(card('family')).toContainText('Allowed on jellyfin');
  await expect(card('friends')).toContainText('Allowed on pals-app');
  // Deleting friends names the route it leaves, which will refuse everyone.
  let question = '';
  page.once('dialog', (d) => {
    question = d.message();
    d.accept();
  });
  await card('friends').getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByText('Group friends deleted')).toBeVisible();
  expect(question).toContain('It leaves the Allow-list of: pals-app.');
  expect(question).toContain('pals-app will refuse everyone');
  // The route stays Restricted, flagged until it gets an Allow-list.
  await page.goto('./#/routes');
  await expect(row.getByText('Restricted', { exact: true })).toBeVisible();
  await expect(row.getByText('empty Allow-list')).toBeVisible();
  expect(problems).toEqual([]);
});

test('sign out and sign in again (any password, any code)', async ({ page }) => {
  await page.goto('./');
  await page.getByRole('button', { name: 'Log out' }).click();
  await page.getByRole('link', { name: 'Sign in', exact: true }).click();
  // Passkeys need a real server: the demo says so.
  await page.getByRole('button', { name: /Sign in with a passkey/ }).click();
  await expect(page.getByText(/not available in the demo/)).toBeVisible();
  await page.getByLabel('Username').fill('admin');
  await page.getByLabel('Password').fill('anything-goes-here');
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByLabel('Authenticator code').fill('123456');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('heading', { level: 2, name: 'Marineris' })).toBeVisible();
});

test('the hub fills the window without scrolling under the demo banner', async ({ page }) => {
  await page.setViewportSize({ width: 1920, height: 1080 });
  await page.goto('./');
  await expect(page.getByText('Jellyfin')).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollHeight)).toBeLessThanOrEqual(1080);
  // The background layer covers the whole width, not only the main column.
  const bg = await page.evaluate(() => {
    const s = getComputedStyle(document.querySelector('.shell'), '::before');
    return { image: s.backgroundImage, left: s.left, right: s.right };
  });
  expect(bg.image).toContain('background.webp');
  expect([bg.left, bg.right]).toEqual(['0px', '0px']);
});

test('pages use the full width left by the sidebar, even on a wide window', async ({ page }) => {
  await page.setViewportSize({ width: 2560, height: 1200 });
  await page.goto('./');
  const clock = page.locator('.hub-clock');
  await expect(clock).toBeVisible();
  const { clockRight, mainRight, padding } = await page.evaluate(() => {
    const main = document.querySelector('.main');
    return {
      clockRight: document.querySelector('.hub-clock').getBoundingClientRect().right,
      mainRight: main.getBoundingClientRect().right,
      padding: parseFloat(getComputedStyle(main).paddingRight),
    };
  });
  expect(mainRight).toBeGreaterThan(2560 - 20);
  expect(clockRight).toBeGreaterThan(mainRight - padding - 40);
});

test.describe('the hub clock', () => {
  // A zone far from the runners' (UTC+14), so a server-time clock would show.
  test.use({ timezoneId: 'Pacific/Kiritimati' });

  test("shows the viewer's local time, and the host name is labelled", async ({ page }) => {
    await page.goto('./');
    const clock = page.locator('.hub-clock');
    await expect(clock).toHaveText(/^\d\d:\d\d:\d\d$/);
    const hour = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', hourCycle: 'h23', timeZone: 'Pacific/Kiritimati' }).format(new Date());
    expect((await clock.textContent()).slice(0, 2)).toBe(hour);
    await expect(clock).toHaveAttribute('title', /^Your local time\. Server: /);
    const host = page.locator('.hub-host');
    await expect(host).toHaveText('homelab');
    await expect(host).toHaveAttribute('title', /machine Marineris runs on/);
  });
});

test('a stack: services with status and icons, editing a service, actions', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks');
  await page.getByRole('link', { name: /media/ }).click();
  const services = page.getByRole('navigation', { name: 'Services' });
  await expect(services.getByRole('button', { name: /jellyfin/ })).toBeVisible();
  await expect(services.getByRole('button', { name: /jellyseerr/ })).toBeVisible();
  // Edit an environment variable and recreate the service.
  await page.getByRole('tab', { name: 'Environment' }).click();
  await page.getByLabel('Value 2', { exact: true }).fill('https://films.mars.example');
  await page.getByRole('button', { name: 'Save & recreate' }).click();
  await expect(page.getByText('jellyfin saved and recreated')).toBeVisible();
  await services.getByRole('button', { name: /compose\.yaml/ }).click();
  await expect(page.getByLabel('compose.yaml')).toHaveValue(/JELLYFIN_PublishedServerUrl: "https:\/\/films\.mars\.example"/);
  await expect(page.getByLabel('compose.yaml')).toHaveValue(/jellyseerr:\n {4}image: fallenbagel/);
  // Stopping one service leaves the stack partly running.
  await services.getByRole('button', { name: /jellyseerr/ }).click();
  await page.getByRole('button', { name: 'Stop', exact: true }).last().click();
  await expect(page.getByText('partly running')).toBeVisible();
  await page.getByRole('tab', { name: 'Terminal' }).click();
  await expect(page.getByText('Coming in Phase 3.')).toBeVisible();
  // The policy applies to edits too.
  await page.getByRole('tab', { name: 'Mounts' }).click();
  await page.getByRole('button', { name: '+ Add mount' }).click();
  await page.getByLabel('Mount 2 type').selectOption('bind');
  await page.getByLabel('Mount 2 host folder').fill('/var/run/docker.sock');
  await page.getByLabel('Mount 2 path in the container').fill('/var/run/docker.sock');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText(/security policy/)).toBeVisible();
  // The server does not allow access to Docker: the line that would is given.
  await expect(page.getByText(/MARINERIS_ALLOWED_BIND_ROOTS=\/srv,\/mnt,\/media,\/var\/run\/docker\.sock and run 'docker compose up -d' again/)).toBeVisible();
  // A refused change stays in the form, to be corrected.
  await expect(page.getByLabel('Mount 2 host folder')).toHaveValue('/var/run/docker.sock');
  expect(problems).toEqual([]);
});

test('branding from the settings', async ({ page }) => {
  await page.goto('./#/settings');
  await page.getByLabel('Name', { exact: true }).fill('Olympus');
  await page.getByLabel('Accent colour (hex)').fill('#3b82f6');
  await page.getByRole('button', { name: 'Save branding' }).click();
  await expect(page.locator('.brand-name')).toHaveText('Olympus');
  await expect(page).toHaveTitle('Olympus');
  await page.getByLabel('Accent colour (hex)').fill('blue');
  await page.getByRole('button', { name: 'Save branding' }).click();
  await expect(page.getByText(/must be a colour/)).toBeVisible();
});

test('proxy & SSO overview: sites and Authelia rules in plain terms', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/proxy');
  await expect(page.getByRole('cell', { name: 'nas.mars.example', exact: true })).toBeVisible();
  await expect(page.getByText('wildcard *.mars.example (DNS-01)').first()).toBeVisible();
  await page.getByRole('button', { name: /Authelia/ }).click();
  // The NAS: admins and Léa get in with two factors, everyone else is denied.
  await expect(page.getByRole('row', { name: /nas\.mars\.example.*group admins, user lea.*two-factor/ })).toBeVisible();
  await expect(page.getByRole('row', { name: /nas\.mars\.example.*anyone.*deny/ })).toBeVisible();
  await page.getByRole('button', { name: 'Generated file' }).click();
  await expect(page.getByText('The Override is suspended: this file does not include it.')).toBeVisible();
  expect(problems).toEqual([]);
});

test('proxy & SSO: only the Owner reads how to delegate the page', async ({ page }) => {
  const problems = watch(page);
  page.on('dialog', (d) => d.accept());
  const hint = page.getByText('To let someone else manage this page');
  await page.goto('./#/proxy');
  await expect(hint).toBeVisible();
  await hint.getByRole('link', { name: 'Users' }).click();
  await expect(page).toHaveURL(/#\/users$/);

  // Once ownership is handed over, admin no longer reads it.
  await page.goto('./#/users/2');
  await page.getByRole('checkbox', { name: 'Administrator (admins)' }).check();
  await page.getByRole('button', { name: 'Save Groups' }).click();
  await page.getByRole('button', { name: 'Make Owner…' }).click();
  await expect(page.locator('.toast', { hasText: 'lea is now the Owner' })).toBeVisible();
  await page.goto('./#/proxy');
  await expect(page.getByRole('heading', { name: 'Sites' })).toBeVisible();
  await expect(hint).toHaveCount(0);
  expect(problems).toEqual([]);
});

// The demo waits 60 ms plus Math.random() * 120 ms before each answer.
const slowBy = (page, seconds) => page.evaluate((r) => { Math.random = () => r; }, (seconds * 1000) / 120);

test('proxy & SSO: switching tabs before the first answer shows the file of the open tab', async ({ page }) => {
  await page.goto('./#/dashboard');
  await expect(page.getByText('containers running')).toBeVisible();
  await slowBy(page, 2);
  await page.getByRole('link', { name: 'Proxy & SSO', exact: true }).click();
  await slowBy(page, 0);
  await page.getByRole('button', { name: /Authelia/ }).click();
  await page.getByRole('button', { name: 'Generated file' }).click();
  await expect(page.locator('pre')).toContainText('access_control:');
  await page.waitForTimeout(2500); // Caddy's answers are in
  await expect(page.locator('pre')).toContainText('access_control:');
});

test('Authelia settings: an out-of-range value is refused, a valid one is applied', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/proxy');
  await page.getByRole('button', { name: /Authelia/ }).click();
  const form = page.getByRole('form', { name: 'Authelia settings' });
  const inactivity = form.getByLabel('Longest inactivity', { exact: true });
  await expect(inactivity).toHaveValue('30');
  await expect(form.getByText('5 minutes to 1 day')).toBeVisible();

  await inactivity.fill('2');
  await form.getByRole('button', { name: 'Save and apply' }).click();
  await expect(form.getByRole('alert')).toHaveText('must be between 5m and 1d');
  // Nothing changed.
  await expect(page.getByText('12h at most, 30m idle')).toBeVisible();

  // A ban shorter than the time failed sign-ins are counted within.
  await inactivity.fill('1');
  await form.getByLabel('Longest inactivity: unit').selectOption('hours');
  await form.getByLabel('Ban lasts', { exact: true }).fill('5');
  await form.getByRole('button', { name: 'Save and apply' }).click();
  await expect(form.getByRole('alert')).toContainText('must be at least the window');

  await form.getByLabel('Ban lasts', { exact: true }).fill('45');
  await form.getByRole('button', { name: 'Save and apply' }).click();
  await expect(page.getByText('12h at most, 1h idle')).toBeVisible();
  await expect(page.getByText('5 failed logins in 10m → banned 45m')).toBeVisible();
  await page.getByRole('button', { name: 'Generated file' }).click();
  await expect(page.locator('pre')).toContainText('inactivity: 1h');
  expect(problems).toEqual([]);
});

test('Authelia Override: previewed, refused, applied and deleted; hidden from other Administrators', async ({ page }) => {
  const problems = watch(page);
  page.on('dialog', (d) => d.accept());
  await page.goto('./#/proxy');
  await page.getByRole('button', { name: /Authelia/ }).click();
  const form = page.getByRole('form', { name: 'Authelia Override' });
  const text = form.getByLabel('Text');
  const file = page.locator('pre').last();
  const show = (view) => page.getByRole('button', { name: view, exact: true }).click();

  // The demo starts with a suspended one (its own test is below).
  await form.getByRole('button', { name: 'Delete' }).click();
  await expect(text).toHaveValue('');
  await show('Generated file');
  await expect(page.getByText(/go in the Authelia Override, on the Overview/)).toBeVisible();
  await show('Overview');

  // Preview shows the diff and applies nothing.
  await text.fill('totp:\n  issuer: Mars server\n  skew: 2');
  await form.getByRole('button', { name: 'Preview' }).click();
  const diff = form.getByRole('region', { name: 'Generated configuration compared with the merged one' });
  await expect(diff).toContainText('-    issuer: Marineris');
  await expect(diff).toContainText('+    issuer: Mars server');
  await expect(diff).toContainText('+    skew: 2');
  await expect(form.getByRole('status')).toContainText('Nothing is applied yet');
  await show('Generated file');
  await expect(file).toContainText('issuer: Marineris');
  await show('Overview');

  // The demo refuses the YAML it cannot read instead of showing a wrong diff.
  await text.fill('totp: {issuer: Mars}');
  await form.getByRole('button', { name: 'Preview' }).click();
  await expect(form.getByRole('status')).toContainText('the demo only reads "key: value" lines');

  // What keeps the server secure is refused, by name.
  await text.fill('regulation:\n  max_retries: 0');
  await form.getByRole('button', { name: 'Preview' }).click();
  await expect(form.getByRole('status')).toContainText('regulation.max_retries: the Login ban is set in the Authelia settings form');
  await form.getByRole('button', { name: 'Apply' }).click();
  await expect(form.getByRole('alert')).toContainText('regulation.max_retries');

  await text.fill('identity_providers:\n  oidc:\n    authorization_policies:\n      family:\n        default_policy: one_factor');
  await form.getByRole('button', { name: 'Preview' }).click();
  await expect(form.getByRole('status')).toContainText('identity_providers.oidc.authorization_policies: who may sign in to a client is set on the OIDC clients page');

  // Token lifetimes apply while a client is enabled (the Immich sample), and
  // wait for one otherwise.
  const lifetimes = 'identity_providers:\n  oidc:\n    lifespans:\n      access_token: 2h';
  await text.fill(lifetimes);
  await form.getByRole('button', { name: 'Preview' }).click();
  await expect(diff).toContainText('+            access_token: 2h');
  await expect(form.getByRole('status')).not.toContainText('is left out');
  await page.goto('./#/oidc-clients');
  const immich = page.getByRole('row', { name: /Immich/ });
  await immich.getByRole('button', { name: 'Delete' }).click();
  await confirmIdentity(page);
  await expect(immich).toHaveCount(0);
  await page.goto('./#/proxy');
  await page.getByRole('button', { name: /Authelia/ }).click();
  await text.fill(lifetimes);
  await form.getByRole('button', { name: 'Preview' }).click();
  await expect(form.getByRole('status')).toContainText('Valid. It changes nothing.');
  await expect(form.getByRole('status')).toContainText('identity_providers.oidc is left out while no OIDC client is enabled');

  await text.fill('totp:\n  issuer: Mars server');
  await form.getByRole('button', { name: 'Apply' }).click();
  await expect(form.getByText('Last changed by admin')).toBeVisible();
  await show('Generated file');
  await expect(page.getByText('It includes the Authelia Override.')).toBeVisible();
  await expect(file).toContainText('issuer: Mars server');

  // Deleted, then set again.
  await show('Overview');
  await form.getByRole('button', { name: 'Delete' }).click();
  await expect(text).toHaveValue('');
  await expect(form.getByRole('button', { name: 'Delete' })).toHaveCount(0);
  await show('Generated file');
  await expect(file).toContainText('issuer: Marineris');
  await show('Overview');
  await text.fill('totp:\n  issuer: Mars server');
  await form.getByRole('button', { name: 'Apply' }).click();
  await expect(form.getByRole('button', { name: 'Delete' })).toBeVisible();

  // Once ownership is handed over, admin only knows that it exists.
  await page.goto('./#/users/2');
  await page.getByRole('checkbox', { name: 'Administrator (admins)' }).check();
  await page.getByRole('button', { name: 'Save Groups' }).click();
  await page.getByRole('button', { name: 'Make Owner…' }).click();
  await expect(page.locator('.toast', { hasText: 'lea is now the Owner' })).toBeVisible();
  await page.goto('./#/proxy');
  await page.getByRole('button', { name: /Authelia/ }).click();
  await expect(page.getByText('An Override is set', { exact: true })).toBeVisible();
  await expect(form).toHaveCount(0);
  await show('Generated file');
  await expect(file).toContainText('issuer: Marineris');
  await expect(page.locator('body')).not.toContainText('Mars server');
  expect(problems).toEqual([]);
});

test('Suspended Override: a banner on every page until it is fixed; removing a site suspends another', async ({ page }) => {
  const problems = watch(page);
  page.on('dialog', (d) => d.accept());
  await page.goto('./');
  const banner = page.getByRole('status', { name: 'Suspended Overrides' });
  const nav = (name) => page.getByRole('navigation').getByRole('link', { name, exact: true }).click();
  const why = 'totp.skew: must be a number between 0 and 2';
  for (const name of ['Hub', 'Dashboard', 'Containers', 'Stacks', 'Volumes & networks', 'Routes', 'Domains & certificates', 'DNS profiles', 'CrowdSec', 'Users', 'Groups', 'Proxy & SSO', 'Audit log', 'Settings', 'Account']) {
    await nav(name);
    await expect(banner).toContainText(`The Authelia Override is suspended: Authelia runs without it. Reason: ${why}`);
  }
  await banner.getByRole('link', { name: /Proxy & SSO/ }).click();
  await expect(page).toHaveURL(/#\/proxy$/);

  // Marked on the page, with its reason; the file does without it.
  const tab = page.getByRole('button', { name: /^Authelia —/ });
  await expect(tab).toContainText('Override suspended');
  await tab.click();
  const form = page.getByRole('form', { name: 'Authelia Override' });
  await expect(form).toContainText(`Reason: ${why}`);
  await page.getByRole('button', { name: 'Generated file' }).click();
  await expect(page.locator('pre')).toContainText('issuer: Marineris');
  await page.getByRole('button', { name: 'Overview', exact: true }).click();

  // Applying it as it is does not help; a corrected text does.
  await form.getByRole('button', { name: 'Apply' }).click();
  await expect(form.getByRole('alert')).toContainText(why);
  await form.getByLabel('Text').fill('totp:\n  issuer: Mars server\n  skew: 2');
  await form.getByRole('button', { name: 'Apply' }).click();
  await expect(banner).toHaveCount(0);
  await expect(tab).not.toContainText('suspended');
  await expect(form).not.toContainText('Suspended');

  // The Caddy sample adds a header to the NAS: without that route it waits.
  await nav('Routes');
  await page.getByRole('row', { name: /nas\.mars\.example/ }).getByRole('button', { name: 'Delete' }).click();
  await expect(banner).toContainText('The Caddy Override is suspended');
  await expect(banner).toContainText('operation 1 (add_handlers on site:nas.mars.example): no such site');
  await nav('Proxy & SSO');
  await page.getByRole('button', { name: 'Generated file' }).click();
  await expect(page.locator('pre')).toContainText('site:media.mars.example');
  await expect(page.locator('pre')).not.toContainText('nas.mars.example');
  await expect(page.locator('pre')).not.toContainText('olympus.example');
  await nav('Audit log');
  await expect(page.getByRole('row', { name: /override\.suspend caddy after: route nas removed/ })).toBeVisible();

  // Without the rights: no banner, a mark on the page and no reason.
  await page.goto('./#/users/2');
  await page.getByRole('checkbox', { name: 'Administrator (admins)' }).check();
  await page.getByRole('button', { name: 'Save Groups' }).click();
  await page.getByRole('button', { name: 'Make Owner…' }).click();
  await expect(page.locator('.toast', { hasText: 'lea is now the Owner' })).toBeVisible();
  await expect(banner).toHaveCount(0);
  await nav('Proxy & SSO');
  await expect(page.getByText('An Override is set', { exact: true })).toBeVisible();
  await expect(page.getByText('suspended', { exact: true })).toBeVisible();
  await expect(page.locator('body')).not.toContainText('no such site');
  expect(problems).toEqual([]);
});

test('a change that takes long says that it is still going on', async ({ page }) => {
  await page.clock.install();
  await page.goto('./#/proxy');
  await expect(page.getByRole('heading', { name: 'Sites' })).toBeVisible();
  const notice = page.getByText('Still working:');
  await slowBy(page, 60);
  await page.getByRole('button', { name: 'Re-apply now' }).click();
  await slowBy(page, 0);
  await page.clock.fastForward(5000);
  await expect(notice).toHaveCount(0);
  await page.clock.fastForward(5000);
  await expect(notice).toBeVisible();
  await page.clock.fastForward(60000);
  await expect(page.locator('.toast', { hasText: 'Configuration re-applied' })).toBeVisible();
  await expect(notice).toHaveCount(0);
});

test('Server e-mail: tested, saved, changed without its password, removed', async ({ page }) => {
  const problems = watch(page);
  page.on('dialog', (d) => d.accept());
  await page.goto('./#/proxy');
  await page.getByRole('button', { name: /Authelia/ }).click();
  const form = page.getByRole('form', { name: 'Server e-mail' });
  await expect(form.getByText('None is set')).toBeVisible();
  await expect(form.getByRole('button', { name: 'Remove' })).toHaveCount(0);

  await form.getByLabel('SMTP server').fill('smtp.mars.example');
  await form.getByLabel('SMTP username').fill('wrong@mars.example');
  await form.getByLabel('Sender').fill('Marineris <server@mars.example>');
  await form.getByRole('button', { name: 'Send a test e-mail' }).click();
  await expect(form.getByRole('alert')).toHaveText('is required');
  await form.getByLabel('SMTP password').fill('demo-password');
  await form.getByRole('button', { name: 'Send a test e-mail' }).click();
  await expect(form.getByRole('status')).toContainText('failed: 535 5.7.8');
  await form.getByLabel('SMTP username').fill('server@mars.example');
  await form.getByRole('button', { name: 'Send a test e-mail' }).click();
  await expect(form.getByRole('status')).toContainText('Test e-mail sent to');
  await form.getByRole('button', { name: 'Save and apply' }).click();
  await expect(form.getByText(/Leave empty to keep the current one/)).toBeVisible();
  await expect(form.getByLabel('SMTP password')).toHaveValue('');

  // Another sender keeps the password; another server asks for it again.
  await form.getByLabel('Sender').fill('server@mars.example');
  await form.getByRole('button', { name: 'Save and apply' }).click();
  // Saved: the button is back to its label.
  await expect(form.getByRole('button', { name: 'Save and apply' })).toBeEnabled();
  await expect(form.getByRole('alert')).toHaveCount(0);
  await form.getByLabel('SMTP server').fill('mail.mars.example');
  await expect(form.getByText('Enter it again: the server or the port changed')).toBeVisible();
  for (const name of ['Send a test e-mail', 'Save and apply']) {
    await form.getByRole('button', { name }).click();
    await expect(form.getByRole('alert')).toHaveText('enter the password again: the host changed');
  }
  await page.getByRole('button', { name: 'Generated file' }).click();
  await expect(page.locator('pre')).toContainText('address: submissions://smtp.mars.example:465');

  await page.getByRole('button', { name: 'Overview' }).click();
  await form.getByRole('button', { name: 'Remove' }).click();
  await expect(form.getByText('None is set')).toBeVisible();
  await page.getByRole('button', { name: 'Generated file' }).click();
  await expect(page.locator('pre')).toContainText('filename: /notifications/notification.txt');
  expect(problems).toEqual([]);
});

test('a service: labels with suggestions, typed mounts', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks/media');
  const services = page.getByRole('navigation', { name: 'Services' });
  await services.getByRole('button', { name: /jellyseerr/ }).click();
  // Make jellyseerr the main service through its labels.
  await page.getByRole('tab', { name: 'Labels' }).click();
  await page.getByRole('button', { name: '+ Add label' }).click();
  await page.getByLabel('Name 1').fill('io.marineris.main');
  await expect(page.locator('.key-help')).toHaveText('Main service: its icon represents the stack.');
  await page.getByLabel('Value 1').selectOption('true');
  // Mounts: a new read-only volume and a host folder.
  await page.getByRole('tab', { name: 'Mounts' }).click();
  await page.getByRole('button', { name: '+ Add mount' }).click();
  await page.getByLabel('Mount 2 volume').selectOption('new');
  await page.getByLabel('Mount 2 new volume name').fill('posters');
  await page.getByLabel('Mount 2 path in the container').fill('/posters');
  await page.getByLabel('Mount 2 read-only').check();
  await page.getByRole('button', { name: '+ Add mount' }).click();
  await page.getByLabel('Mount 3 type').selectOption('bind');
  await page.getByLabel('Mount 3 host folder').fill('/srv/media/requests');
  await page.getByLabel('Mount 3 path in the container').fill('/imports');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText(/jellyseerr saved/)).toBeVisible();
  await services.getByRole('button', { name: /compose\.yaml/ }).click();
  const compose = page.getByLabel('compose.yaml');
  await expect(compose).toHaveValue(/- posters:\/posters:ro/);
  await expect(compose).toHaveValue(/- \/srv\/media\/requests:\/imports/);
  await expect(compose).toHaveValue(/\n {2}posters: \{\}/);
  await expect(compose).toHaveValue(/jellyseerr:[\s\S]*io\.marineris\.main: "true"/);
  // A container path must be absolute.
  await services.getByRole('button', { name: /jellyfin/ }).click();
  await page.getByRole('tab', { name: 'Mounts' }).click();
  await page.getByLabel('Mount 1 path in the container').fill('config');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText(/must be absolute/)).toBeVisible();
  expect(problems).toEqual([]);
});

test('both stack editors show each policy finding with its level', async ({ page }) => {
  const problems = watch(page);
  const compose = 'services:\n  app:\n    image: alpine:3\n    cap_add: [NET_ADMIN]\n    pre_start:\n      - command: ["true"]\n        volumes:\n          - /etc:/host\n';
  const findings = page.getByRole('list', { name: 'Policy findings' }).getByRole('listitem');
  const shown = async () => {
    await page.getByRole('button', { name: 'Check policy' }).click();
    await expect(findings).toHaveCount(3);
    await expect(findings.nth(1)).toContainText(/refused\s*app\s*pre_start: true\s*'pre_start' cannot work here.*nobody can accept it/);
    await expect(findings.nth(0)).toContainText(/unsafe\s*app\s*cap_add: NET_ADMIN\s*capability NET_ADMIN .*the Owner can accept it/);
    await expect(findings.nth(2)).toContainText(/refused\s*app\s*pre_start\.volumes: \/etc:\/host:rw\s*bind mount of \/etc .*nobody can accept it/);
  };
  await page.goto('./#/stacks/media');
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await page.getByRole('button', { name: 'Check policy' }).click();
  await expect(page.getByText('No policy findings.')).toBeVisible();
  await page.getByLabel('compose.yaml').fill(compose);
  await shown();
  await page.goto('./#/stacks');
  await page.getByRole('button', { name: 'New stack' }).click();
  await page.getByLabel('Name', { exact: true }).fill('app');
  await page.getByLabel('compose.yaml').fill(compose);
  await shown();
  expect(problems).toEqual([]);
});

test('stack buttons fit the state and explain themselves; rename', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks/media');
  const header = page.locator('.card').first();
  // A running stack offers "Apply changes", not "Deploy", and every button has a tooltip.
  await expect(header.getByRole('button', { name: 'Apply changes' })).toBeVisible();
  await expect(header.getByRole('button', { name: 'Deploy', exact: true })).toHaveCount(0);
  for (const b of await header.getByRole('button').all()) expect(await b.getAttribute('title')).toBeTruthy();
  for (const b of await page.locator('.service-panel .spread').first().getByRole('button').all()) expect(await b.getAttribute('title')).toBeTruthy();
  // Saving a service without recreating it leaves changes to apply.
  await page.getByRole('tab', { name: 'Environment' }).click();
  await page.getByLabel('Value 2', { exact: true }).fill('https://films.mars.example');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText('changes not applied')).toBeVisible();
  await header.getByRole('button', { name: 'Apply changes' }).click();
  await expect(page.getByText('changes not applied')).toHaveCount(0);
  // Rename.
  await header.getByRole('button', { name: 'Rename' }).click();
  await page.getByLabel('New name').fill('films');
  await page.getByRole('button', { name: 'Rename', exact: true }).last().click();
  await expect(page.getByText('Stack renamed to films')).toBeVisible();
  expect(page.url()).toContain('#/stacks/films');
  await page.getByRole('link', { name: 'All stacks' }).click();
  await expect(page.getByRole('link', { name: /films/ })).toBeVisible();
  await expect(page.getByRole('link', { name: /^media/ })).toHaveCount(0);
  expect(problems).toEqual([]);
});

// Confirms the visitor's identity: the demo takes any password and code.
async function confirmIdentity(page) {
  const dialog = page.getByRole('dialog').filter({ hasText: "Confirm it's you" });
  await dialog.getByLabel('Password').fill('demo');
  await dialog.getByLabel('Authenticator code').fill('123456');
  await dialog.getByRole('button', { name: 'Confirm' }).click();
}

test('the Owner accepts an Unsafe stack, then deploys it', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks');
  const row = page.getByRole('row', { name: /home/ });
  await row.getByRole('button', { name: 'Deploy' }).click();
  const list = page.getByRole('table', { name: 'Unsafe settings' });
  await expect(list.getByRole('row')).toHaveCount(3);
  await expect(page.getByRole('table', { name: 'Images' }).getByRole('cell')).toHaveText(['home-assistant', 'ghcr.io/home-assistant/home-assistant:2026.12']);
  await expect(list.getByRole('row').nth(2)).toContainText(/home-assistant\s*devices\s*\/dev\/ttyACM0:\/dev\/ttyUSB0:rwm\s*direct access to host devices/);
  // Nothing happens without accepting.
  await page.getByRole('button', { name: 'Cancel' }).click();
  await expect(row).toContainText('0 / 0 running');
  await row.getByRole('button', { name: 'Open' }).click();
  await expect(page.getByText('waits for the Owner', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Deploy', exact: true }).click();
  await page.getByRole('button', { name: 'Accept and deploy' }).click();
  await confirmIdentity(page);
  await expect(page.getByText('home deployed')).toBeVisible();
  await expect(page.getByText('unsafe, accepted')).toBeVisible();
  // An edit that changes nothing unsafe is not asked about.
  await page.getByLabel('Image', { exact: true }).fill('ghcr.io/home-assistant/home-assistant:2027.1');
  await page.getByRole('button', { name: 'Save & recreate' }).click();
  await expect(page.getByText('home-assistant saved and recreated')).toBeVisible();
  // A value changed in .env is.
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await page.getByLabel(/^\.env/).fill('ZIGBEE_STICK=/dev/sda');
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(list.getByRole('row', { name: /sda/ })).not.toContainText('already accepted');
  await expect(list.getByRole('row', { name: /NET_ADMIN/ })).toContainText('already accepted');
  await page.getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByText('waits for the Owner', { exact: true })).toBeVisible();
  await page.goto('./#/audit');
  await expect(page.getByText('home-assistant: cap_add = NET_ADMIN; home-assistant: devices = (value not in the file)')).toBeVisible();
  expect(problems).toEqual([]);
});

// Somebody else changes a stack while this page is open.
async function elsewhere(page, name, from, to) {
  const s = await call(page, 'GET', `/api/stacks/${name}`);
  await call(page, 'PUT', `/api/stacks/${name}`, { compose: s.compose.replace(from, to), env: s.env });
}

test('the Owner accepts the file the page shows, not one saved since', async ({ page }) => {
  const problems = watch(page);
  const dialog = page.getByRole('dialog');
  const images = dialog.getByRole('table', { name: 'Images' });
  await page.goto('./#/stacks/home');
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  const file = page.getByLabel('compose.yaml', { exact: true });
  await expect(file).toHaveValue(/home-assistant:2026\.12/);
  // Before the dialog opens.
  await elsewhere(page, 'home', 'home-assistant:2026.12', 'home-assistant:other');
  await page.getByRole('button', { name: 'Review and accept' }).click();
  await expect(images).toContainText('home-assistant:2026.12');
  await dialog.getByRole('button', { name: 'Accept', exact: true }).click();
  await confirmIdentity(page);
  await expect(dialog.getByText(/changed since it was shown, and nothing was accepted/)).toBeVisible();
  await expect(images).toContainText('home-assistant:other');
  await expect(file).toHaveValue(/home-assistant:other/);
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByText('waits for the Owner', { exact: true })).toBeVisible();
  // From the button that deploys: the page shows the file first.
  await elsewhere(page, 'home', 'home-assistant:other', 'home-assistant:third');
  await page.getByRole('button', { name: 'Deploy', exact: true }).click();
  await expect(page.getByText(/changed since this page showed it/)).toBeVisible();
  await expect(dialog).toHaveCount(0);
  await expect(file).toHaveValue(/home-assistant:third/);
  await page.getByRole('button', { name: 'Deploy', exact: true }).click();
  await expect(images).toContainText('home-assistant:third');
  await dialog.getByRole('button', { name: 'Accept and deploy' }).click();
  await expect(page.getByText('home deployed')).toBeVisible();
  expect(problems).toEqual([]);
});

test('from the list, the Owner sees the images of a stack that changed', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks');
  const row = page.getByRole('row', { name: /home/ });
  await row.getByRole('button', { name: 'Deploy' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('table', { name: 'Images' })).toContainText('home-assistant:2026.12');
  await elsewhere(page, 'home', 'home-assistant:2026.12', 'home-assistant:other');
  await dialog.getByRole('button', { name: 'Accept and deploy' }).click();
  await confirmIdentity(page);
  await expect(dialog.getByText(/changed since it was shown, and nothing was accepted/)).toBeVisible();
  await expect(dialog.getByRole('table', { name: 'Images' })).toContainText('home-assistant:other');
  await dialog.getByRole('button', { name: 'Accept and deploy' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(row).toContainText('1 / 1 running');
  expect(problems).toEqual([]);
});

test('unsaved text stays when the stored file changes, and the page says so', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks/home');
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  const file = page.getByLabel('compose.yaml', { exact: true });
  const mine = '# mine\n' + (await file.inputValue());
  await file.fill(mine);
  await elsewhere(page, 'home', 'home-assistant:2026.12', 'home-assistant:other');
  await page.getByRole('button', { name: 'Review and accept' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Accept', exact: true }).click();
  await confirmIdentity(page);
  await expect(page.getByRole('dialog').getByText(/nothing was accepted/)).toBeVisible();
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click();
  await expect(file).toHaveValue(mine);
  const notice = page.getByRole('status').filter({ hasText: 'no longer the one you started from' });
  await notice.getByText('Stored file', { exact: true }).click();
  await expect(notice.getByLabel('Stored compose.yaml')).toContainText('home-assistant:other');
  await notice.getByRole('button', { name: 'Discard my text' }).click();
  await expect(notice).toHaveCount(0);
  await expect(file).toHaveValue(/home-assistant:other/);
  // The form of a service neither replaces that text, nor a file it did not show.
  await file.fill(mine);
  await elsewhere(page, 'home', 'unless-stopped', 'always');
  await page.getByRole('button', { name: /^home-assistant/ }).click();
  await page.getByLabel('Image', { exact: true }).fill('x:1');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText(/changed since this page showed it/)).toBeVisible();
  await expect(page.getByLabel('Image', { exact: true })).toHaveValue('x:1');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText('home-assistant saved: the stack waits for the Owner')).toBeVisible();
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await expect(file).toHaveValue(mine);
  await expect(notice).toBeVisible();
  // Nor does saving it replace a file the page did not show.
  await elsewhere(page, 'home', 'x:1', 'x:2');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText(/Your text in compose\.yaml is kept/)).toBeVisible();
  await expect(file).toHaveValue(mine);
  await expect(notice.getByLabel('Stored compose.yaml')).toContainText('x:2');
  // Saved, it is the stored file.
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText('Stack home saved: it waits for the Owner')).toBeVisible();
  await expect(notice).toHaveCount(0);
  await expect(file).toHaveValue(mine);
  expect(problems).toEqual([]);
});

test('access to Docker that the server does not allow says who can', async ({ page }) => {
  await page.goto('./#/stacks/media');
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await page.getByLabel('compose.yaml', { exact: true }).fill('services:\n  a:\n    image: x\n    volumes: ["/var/run/docker.sock:/s"]\n');
  await page.getByRole('button', { name: 'Check policy' }).click();
  await expect(page.getByRole('list', { name: 'Policy findings' })).toContainText(/MARINERIS_ALLOWED_BIND_ROOTS=.*\(the Owner can accept it once the server allows it\)/);
});

// Once ownership is handed over, admin is any other Administrator.
async function handOver(page) {
  await page.goto('./#/users/2');
  page.on('dialog', (d) => d.accept());
  await page.getByRole('checkbox', { name: 'Administrator (admins)' }).check();
  await page.getByRole('button', { name: 'Save Groups' }).click();
  await page.getByRole('button', { name: 'Make Owner…' }).click();
  await expect(page.locator('.toast', { hasText: 'lea is now the Owner' })).toBeVisible();
}

test('other Administrators run an accepted stack, and only the Owner changes it', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks/home');
  await page.getByRole('button', { name: 'Deploy', exact: true }).click();
  await page.getByRole('button', { name: 'Accept and deploy' }).click();
  await confirmIdentity(page);
  await expect(page.getByText('home deployed')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Rename' })).toBeEnabled();
  await handOver(page);

  await page.goto('./#/stacks');
  const row = page.getByRole('row', { name: /home/ });
  await expect(row.getByRole('button', { name: 'Delete' })).toBeDisabled();
  await expect(page.getByRole('row', { name: /media/ }).getByRole('button', { name: 'Delete' })).toBeEnabled();
  await row.getByRole('button', { name: 'Open' }).click();
  await expect(page.getByText(/^Only the Owner can edit, rename or delete this stack/)).toBeVisible();
  for (const name of ['Rename', 'Delete']) await expect(page.getByRole('button', { name, exact: true })).toBeDisabled();
  await expect(page.getByLabel('Image', { exact: true })).toBeDisabled();
  await page.getByRole('tab', { name: 'Mounts' }).click();
  await expect(page.getByLabel('Mount 1 path in the container')).toBeDisabled();
  await expect(page.getByRole('button', { name: /^Save/ })).toHaveCount(0);
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await expect(page.getByLabel('compose.yaml', { exact: true })).not.toBeEditable();
  await expect(page.getByLabel(/^\.env/)).not.toBeEditable();
  await expect(page.getByRole('button', { name: /^Save/ })).toHaveCount(0);
  for (const [name, done] of [['Apply changes', 'home: changes applied'], ['Restart', 'home restarted'], ['Update', 'home: the update has started']]) {
    await page.getByRole('button', { name, exact: true }).click();
    await expect(page.getByText(done)).toBeVisible();
  }
  // A stack nobody accepted anything of is still everyone's.
  await page.goto('./#/stacks/monitoring');
  await expect(page.getByRole('button', { name: 'Rename' })).toBeEnabled();
  expect(problems).toEqual([]);
});

test('the update of a service starts, and goes on after the answer', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks/media');
  const update = page.getByRole('button', { name: 'Update image', exact: true });
  await update.click();
  await expect(page.getByText('jellyfin: the update has started')).toBeVisible();
  // Until it is over, the page says why nothing else can be done.
  await expect(page.getByText(/^An update of this stack is running/)).toBeVisible();
  for (const name of ['Apply changes', 'Update', 'Rename', 'Delete', 'Recreate', 'Update image']) await expect(page.getByRole('button', { name, exact: true })).toBeDisabled();
  await page.getByRole('tab', { name: 'Icon' }).click();
  await expect(page.getByRole('button', { name: 'Set icon' })).toBeEnabled();
  await expect.poll(async () => (await call(page, 'GET', '/api/stacks/media/services')).update.outcome).toBe('updated');
  await expect(update).toBeEnabled({ timeout: 10_000 });
  await expect(page.getByText(/^An update of this stack is running/)).toHaveCount(0);
  expect(problems).toEqual([]);
});

test('the update of a stack changes only what has a newer image, and says when nothing has', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks/media');
  const summary = () => call(page, 'GET', '/api/stacks/media/services');
  const available = async () => (await summary()).services.filter((s) => s.update_check?.state === 'update_available').map((s) => s.name);
  const update = page.getByRole('button', { name: 'Update', exact: true });
  const newer = await available();
  expect(newer.length).toBeGreaterThan(0);
  for (const [outcome, updated] of [['updated', newer], ['up_to_date', []]]) {
    await update.click();
    await expect(page.getByText('media: the update has started').last()).toBeVisible();
    await expect.poll(async () => (await summary()).update.outcome).toBe(outcome);
    expect((await summary()).update.updated).toEqual(updated);
    await expect(update).toBeEnabled({ timeout: 10_000 });
  }
  expect(await available()).toEqual([]);
  expect(problems).toEqual([]);
});

test('a service returns to the image it ran before its update', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks/media');
  const jellyfin = async () => (await call(page, 'GET', '/api/stacks/media/services')).services.find((s) => s.name === 'jellyfin');
  const make = async (action, outcome) => {
    expect((await call(page, 'POST', `/api/stacks/media/services/jellyfin/${action}`)).update.return).toBe(action === 'return');
    await expect.poll(async () => (await call(page, 'GET', '/api/stacks/media/services')).update.outcome).toBe(outcome);
  };
  expect((await jellyfin()).previous_image).toBeNull();
  await make('update', 'updated');
  expect((await jellyfin()).previous_image.gone).toBe(false);
  await make('return', 'returned');
  expect((await jellyfin()).previous_image).toBeNull();
  expect((await jellyfin()).update_check).toMatchObject({ state: 'update_available', left: 'returned' });
  expect(problems).toEqual([]);
});

test('the lists of stacks and containers refuse to change a stack during its update', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks/media');
  for (const [link, button] of [['Stacks', 'Stop'], ['Containers', 'Restart']]) {
    await page.goto('./#/stacks/media');
    await expect(page.getByRole('button', { name: 'Update image', exact: true })).toBeEnabled({ timeout: 10_000 });
    await page.getByRole('button', { name: 'Update image', exact: true }).click();
    await expect(page.getByText('jellyfin: the update has started')).toBeVisible();
    await page.goto(`./#/${link.toLowerCase()}`);
    const row = page.getByRole('row', { name: /jellyfin|^media/ }).filter({ hasText: 'updating' }).first();
    await expect(row.getByRole('button', { name: button })).toBeDisabled();
    // The buttons come back by themselves.
    await expect(page.getByText('updating', { exact: true })).toHaveCount(0, { timeout: 10_000 });
    await expect(page.getByRole('row', { name: /media/ }).getByRole('button', { name: button }).first()).toBeEnabled();
  }
  expect(problems).toEqual([]);
});

test('an update never applies a file that was only saved', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks/media');
  await page.getByLabel('Restart policy').selectOption('always');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText('changes not applied')).toBeVisible();
  await page.getByRole('button', { name: 'Update image', exact: true }).click();
  await expect(page.getByText(/apply the changes first, an update never does it/)).toBeVisible();
  await page.getByRole('button', { name: 'Apply changes' }).click();
  await expect(page.getByText('changes not applied')).toHaveCount(0);
  await page.getByRole('button', { name: 'Update image', exact: true }).click();
  await expect(page.getByText('jellyfin: the update has started')).toBeVisible();
  expect(problems).toEqual([]);
});

test('a stack both accepted and refused says who can correct it', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks/home');
  await page.getByRole('button', { name: 'Review and accept' }).click();
  await page.getByRole('button', { name: 'Accept', exact: true }).click();
  await confirmIdentity(page);
  await expect(page.getByText('unsafe, accepted')).toBeVisible();
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  const file = page.getByLabel('compose.yaml', { exact: true });
  await file.fill((await file.inputValue()).replace('    restart:', '    volumes_from: [other]\n    restart:'));
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText(/It can still be edited, started/)).toBeVisible();
  await handOver(page);
  await page.goto('./#/stacks/home');
  await expect(page.getByText(/Only the Owner can correct or delete it/)).toBeVisible();
  await expect(page.getByText(/It can still be edited/)).toHaveCount(0);
  await expect(page.getByText(/^Only the Owner can edit, rename or delete this stack/)).not.toContainText('deploy');
  await expect(page.getByLabel('Image', { exact: true })).toBeDisabled();
  expect(problems).toEqual([]);
});

test('an Unsafe stack waits for the Owner when someone else writes it', async ({ page }) => {
  const problems = watch(page);
  await handOver(page);
  await page.goto('./#/stacks');
  await page.getByRole('button', { name: 'New stack' }).click();
  await page.getByLabel('Name', { exact: true }).fill('vpn');
  await page.getByLabel('compose.yaml').fill('services:\n  vpn:\n    image: vpn:1\n    cap_add: [NET_ADMIN]\n');
  await page.getByRole('button', { name: 'Save & deploy' }).click();
  await expect(page.getByText('Stack vpn saved: it waits for the Owner')).toBeVisible();
  await expect(page.getByText(/waits for the Owner, who alone can accept the settings below/)).toBeVisible();
  await expect(page.getByRole('list', { name: 'Policy findings' }).getByRole('listitem')).toHaveText(/unsafe\s*vpn\s*cap_add: NET_ADMIN/);
  await expect(page.getByRole('button', { name: 'Review and accept' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Deploy', exact: true }).click();
  await expect(page.getByText(/^the stack waits for the Owner/)).toBeVisible();
  expect(problems).toEqual([]);
});

test('the list marks the stacks to accept and those the rules refuse', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks');
  await expect(page.getByRole('row', { name: /home/ }).getByText('to accept', { exact: true })).toBeVisible();
  const row = page.getByRole('row', { name: /backup/ });
  await expect(row.getByText('refused', { exact: true })).toBeVisible();
  await expect(page.getByRole('row', { name: /media|monitoring/ }).locator('.badge', { hasText: /to accept|refused/ })).toHaveCount(0);
  // The reasons are on its own page, with what can still be done.
  await row.getByRole('button', { name: 'Open' }).click();
  await expect(page.getByText(/cannot be deployed as it is.*Stopping it removes its containers: it then needs a deployment/s)).toBeVisible();
  await expect(page.getByRole('list', { name: 'Policy findings' }).getByRole('listitem')).toHaveText(/refused\s*restic\s*volumes_from/);
  await page.getByRole('button', { name: 'Apply changes' }).click();
  await expect(page.getByText(/^the stack violates the security policy/)).toBeVisible();
  const header = page.locator('.card').first();
  await header.getByRole('button', { name: 'Restart' }).click();
  await expect(page.getByText('backup restarted')).toBeVisible();
  // Once corrected it is deployed like any other.
  await page.getByRole('button', { name: /compose\.yaml/ }).click();
  await page.getByLabel('compose.yaml').fill('services:\n  restic:\n    image: mazzolino/restic:1.8\n');
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByText('Stack backup deployed')).toBeVisible();
  await page.getByRole('link', { name: 'All stacks' }).click();
  await expect(row).toBeVisible();
  await expect(row.getByText('refused', { exact: true })).toHaveCount(0);
  expect(problems).toEqual([]);
});

test('no stack takes the name of the Compose project of Marineris', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/stacks');
  await page.getByRole('button', { name: 'New stack' }).click();
  await page.getByLabel('Name', { exact: true }).fill('marineris');
  await page.getByRole('button', { name: 'Check policy' }).click();
  await expect(page.getByText(/Compose project.*\(nobody can accept it\)/)).toBeVisible();
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText(/^name: this is the name of Marineris's own Compose project/)).toBeVisible();
  await page.goto('./#/stacks/media');
  await page.getByRole('button', { name: 'Rename' }).click();
  await page.getByLabel('New name').fill('marineris');
  await page.getByRole('button', { name: 'Rename', exact: true }).last().click();
  await expect(page.getByRole('dialog').getByText(/Marineris's own Compose project/)).toBeVisible();
  expect(problems).toEqual([]);
});

test('route icons follow their service; a route icon of its own can be undone', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/routes');
  // A new route to a stack's container shows its service's icon, without a choice to make.
  await page.getByRole('button', { name: 'New route' }).click();
  await page.getByLabel('Container', { exact: true }).selectOption('jellyseerr');
  await expect(page.getByLabel('Icon', { exact: true }).locator('option:checked')).toHaveText('The icon of its service, media › jellyseerr');
  await page.getByLabel('Subdomain').fill('requests');
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByRole('cell', { name: /requests\.mars\.example/ })).toBeVisible();

  // Jellyfin: only its own stack and that stack's services can be chosen.
  await page.getByRole('row', { name: /media\.mars\.example/ }).getByRole('button', { name: 'Edit' }).click();
  await expect(page.getByLabel('Icon', { exact: true }).locator('option:checked')).toHaveText('Keep: the icon of its service, media › jellyfin');
  await page.getByLabel('Icon', { exact: true }).selectOption('stack');
  const choices = await page.getByLabel('Stack or service whose icon to use').locator('option').allTextContents();
  expect(choices).toEqual(['media (stack)', 'media › jellyfin', 'media › jellyseerr']);
  await page.getByRole('button', { name: 'Cancel' }).click();
  // An external route has no stack: no stack or service choice at all.
  await page.getByRole('row', { name: /nas\.mars\.example/ }).getByRole('button', { name: 'Edit' }).click();
  await expect(page.getByLabel('Icon', { exact: true }).locator('option[value="stack"]')).toHaveCount(0);
  await page.getByRole('button', { name: 'Cancel' }).click();
  await page.getByRole('row', { name: /media\.mars\.example/ }).getByRole('button', { name: 'Edit' }).click();
  // Give it an icon of its own, then go back: the service's icon is intact.
  await page.getByLabel('Icon', { exact: true }).selectOption('url');
  await page.getByPlaceholder('https://example.com/icon.png').fill('https://example.com/films.png');
  // Each save finishes (the dialog closes) before the route is opened again.
  const routeDialog = page.locator('dialog[open]');
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(routeDialog).toHaveCount(0);
  await page.getByRole('row', { name: /media\.mars\.example/ }).getByRole('button', { name: 'Edit' }).click();
  await expect(page.getByLabel('Icon', { exact: true }).locator('option:checked')).toHaveText('Keep: its own icon');
  await page.getByLabel('Icon', { exact: true }).selectOption('auto');
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(routeDialog).toHaveCount(0);
  await page.getByRole('link', { name: 'Hub', exact: true }).click();
  await expect(page.getByRole('link', { name: /^Jellyfin/ }).locator('img')).toHaveAttribute('src', /^data:image\/svg/);
  await expect(page.getByRole('link', { name: /^jellyseerr/ }).locator('img')).toHaveAttribute('src', /^data:image\/svg/);

  // Changing the service's icon changes the route's.
  await page.goto('./#/stacks/media');
  await page.getByRole('tab', { name: 'Icon' }).click();
  await page.getByRole('button', { name: 'From a URL' }).click();
  await page.getByLabel('Image URL').fill('https://example.com/new-jellyfin.png');
  await page.getByRole('button', { name: 'Set icon' }).click();
  await expect(page.getByText('Icon updated')).toBeVisible();
  await page.getByRole('link', { name: 'Hub', exact: true }).click();
  await expect(page.getByRole('link', { name: /^Jellyfin/ }).locator('img')).toHaveAttribute('src', 'https://example.com/new-jellyfin.png');
  expect(problems).toEqual([]);
});

test('Caddy Override: the sample, Preview, refusals, delete; hidden from other Administrators', async ({ page }) => {
  const problems = watch(page);
  page.on('dialog', (d) => d.accept());
  await page.goto('./#/proxy');
  const tab = page.getByRole('button', { name: /^Caddy/ });
  await expect(tab).toContainText('Override');
  const form = page.getByRole('form', { name: 'Caddy Override' });
  const text = form.getByLabel('Text');
  const file = page.locator('pre').last();
  const show = (view) => page.getByRole('button', { name: view, exact: true }).click();
  const preview = () => form.getByRole('button', { name: 'Preview' }).click();
  await expect(text).toHaveValue(/site:nas\.mars\.example/);
  await expect(page.getByRole('region', { name: 'Anchors' }).getByRole('row', { name: /app:pki/ })).toContainText('merge');
  await show('Generated file');
  await expect(page.getByText('It includes the Caddy Override.')).toBeVisible();
  await expect(file).toContainText('status.olympus.example');
  await show('Overview');

  // Preview compares with the generated file and applies nothing.
  await expect(text).toHaveValue(/status\.olympus\.example/);
  const op = (action, anchor, payload) => JSON.stringify([{ action, anchor, payload }]);
  const site = (host) => op('add_route', 'server:edge', { match: [{ host: [host] }], handle: [{ handler: 'static_response', body: 'hi' }] });
  await text.fill(site('blog.olympus.example'));
  await preview();
  await expect(form.getByRole('status')).toContainText('Accepted. Caddy itself checks it when you apply. Nothing is applied yet');
  await expect(form.getByRole('region', { name: /^Generated configuration/ })).toContainText('"blog.olympus.example"');
  await show('Generated file');
  await expect(file).toContainText('status.olympus.example');
  await expect(file).not.toContainText('blog.olympus.example');
  await show('Overview');

  // What would open a hole is refused, by name.
  for (const [value, why] of [
    [op('add_handlers', 'marineris-ui', []), 'operation 1 (add_handlers on marineris-ui): the Marineris web interface cannot be changed'],
    [site('*.olympus.example'), 'without wildcard'],
    [site('nas.mars.example'), 'is used by the route "nas"'],
    [op('add_handlers', 'site:nas.mars.example', [{ handler: 'static_response', body: '{env.HOME}' }]), 'the placeholder {env.HOME} is refused'],
    [op('add_handlers', 'site:nas.mars.example', [{ handler: 'reverse_proxy', upstreams: [{ dial: 'authelia:9091' }] }]), "is one of Marineris's own services"],
    [op('add_handlers', 'site:nas.mars.example', [{ handler: 'file_server', root: '/' }]), 'must be a static folder'],
    [op('merge', 'app:tls', { automation: { policies: [{ subjects: ['nas.mars.example'] }] } }), 'is used by the route "nas"'],
    [op('add_handlers', 'site:gone.mars.example', [{ handler: 'encode', encodings: { gzip: {} } }]), 'no such site'],
  ]) {
    await text.fill(value);
    await preview();
    await expect(form.getByRole('status')).toContainText(why);
  }
  await form.getByRole('button', { name: 'Apply' }).click();
  await expect(form.getByRole('alert')).toContainText('no such site');

  // Applied, deleted, applied again.
  await text.fill(site('blog.olympus.example'));
  await form.getByRole('button', { name: 'Apply' }).click();
  await expect(page.locator('.toast', { hasText: 'Caddy Override saved and applied' })).toBeVisible();
  await show('Generated file');
  await expect(file).toContainText('blog.olympus.example');
  await show('Overview');
  await form.getByRole('button', { name: 'Delete' }).click();
  await expect(tab).not.toContainText('Override');
  await expect(text).toHaveValue('');
  await text.fill(site('blog.olympus.example'));
  await form.getByRole('button', { name: 'Apply' }).click();
  await expect(tab).toContainText('Override');

  // Once ownership is handed over, admin only knows that it exists.
  await page.goto('./#/users/2');
  await page.getByRole('checkbox', { name: 'Administrator (admins)' }).check();
  await page.getByRole('button', { name: 'Save Groups' }).click();
  await page.getByRole('button', { name: 'Make Owner…' }).click();
  await expect(page.locator('.toast', { hasText: 'lea is now the Owner' })).toBeVisible();
  await page.goto('./#/proxy');
  await expect(page.getByText('An Override is set', { exact: true })).toBeVisible();
  await expect(form).toHaveCount(0);
  await show('Generated file');
  await expect(file).toContainText('nas.mars.example');
  await expect(page.locator('body')).not.toContainText('olympus.example');

  // Nor may admin read the logs of Caddy and Authelia, which may quote it.
  await page.goto('./#/containers');
  const logs = (name) => page.getByRole('row').filter({ has: page.getByText(name, { exact: true }) }).getByRole('button', { name: 'Logs' });
  await expect(logs('jellyfin')).toHaveCount(1);
  await expect(logs('marineris-crowdsec')).toHaveCount(1);
  await expect(logs('marineris-caddy')).toHaveCount(0);
  await expect(logs('marineris-authelia')).toHaveCount(0);
  expect(problems).toEqual([]);
});

test('restoring a version: its Override and Authelia settings come back and stay; what cannot be is refused', async ({ page }) => {
  const problems = watch(page);
  let asked = '';
  page.on('dialog', (d) => {
    asked = d.message();
    d.accept();
  });
  await page.goto('./#/proxy');
  const show = (name) => page.getByRole('button', { name, exact: true }).click();
  const nav = (name) => page.getByRole('navigation').getByRole('link', { name, exact: true }).click();
  const row = (id) => page.getByRole('row', { name: new RegExp(`^${id} `) });
  const restore = (id) => row(id).getByRole('button', { name: 'Restore' }).click();
  const toast = (id) => page.locator('.toast', { hasText: `Version #${id} restored` });
  const caddy = page.getByRole('button', { name: /^Caddy —/ });
  const authelia = page.getByRole('button', { name: /^Authelia —/ });
  const alert = page.getByRole('alert').filter({ hasText: 'was not restored' });

  // Caddy: without its Override, then with it, also after another change.
  await expect(caddy).toContainText('Override');
  await show('History');
  await expect(row(2).getByRole('button', { name: 'Restore' })).toHaveCount(0); // it never ran
  await restore(6);
  await expect(toast(6)).toBeVisible();
  expect(asked).toContain('Restore Caddy version #6');
  expect(asked).toContain('or is removed if there was none. Routes, Domains, Users, Groups and other settings stay as they are now.');
  await expect(caddy).not.toContainText('Override');
  await restore(7);
  await expect(toast(7)).toBeVisible();
  await expect(caddy).toContainText('Override');
  await expect(page.getByRole('row', { name: /rollback to version 7 applied/ })).toBeVisible();
  await nav('Routes');
  await page.getByRole('row', { name: /docs\.valles\.example/ }).getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByRole('row', { name: /docs\.valles\.example/ })).toHaveCount(0);
  await nav('Proxy & SSO');
  await show('Generated file');
  await expect(page.locator('pre')).toContainText('status.olympus.example');

  // Made before versions recorded what they were made from.
  await show('History');
  await restore(3);
  await expect(toast(3)).toBeVisible();
  expect(asked).toContain('made before 0.2.3: its file is put back exactly as it was, and the next change replaces it');

  // Its site is gone: refused, and the reason stays on the page.
  await nav('Routes');
  await page.getByRole('row', { name: /nas\.mars\.example/ }).getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByRole('row', { name: /nas\.mars\.example/ })).toHaveCount(0);
  await nav('Proxy & SSO');
  await expect(caddy).toContainText('Override suspended');
  await show('History');
  await restore(7);
  await expect(alert).toContainText('Version #7 was not restored: operation 1 (add_handlers on site:nas.mars.example): no such site');
  await expect(caddy).toContainText('Override suspended');

  // Authelia: settings and Override together.
  await authelia.click();
  await expect(alert).toHaveCount(0);
  await restore(8); // today's rules refuse its Override
  await expect(alert).toContainText('totp.skew: must be a number between 0 and 2');
  await restore(4);
  await expect(toast(4)).toBeVisible();
  expect(asked).toContain('The Authelia settings (sessions, Login ban, passwords) and the Authelia Override go back');
  await expect(authelia).not.toContainText('Override');
  await restore(9); // it was suspended then
  await expect(toast(9)).toContainText('Its Override is still suspended: save it again to use it.');
  await expect(page.getByRole('status', { name: 'Suspended Overrides' })).toContainText('it was already suspended in version 9, which was restored');
  await restore(4);
  await expect(authelia).not.toContainText('Override');
  await show('Generated file');
  await expect(page.locator('pre')).toContainText('inactivity: 1h');
  await nav('Audit log');
  await expect(page.getByRole('row', { name: /config\.rollback authelia version 4; inactivity: 30m → 1h; Override removed/ }).first()).toBeVisible();
  expect(problems).toEqual([]);
});

test('the page of a stack fits the width of a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  for (const name of ['media', 'backup', 'home']) {
    await page.goto('./#/stacks');
    await page.goto(`./#/stacks/${name}`);
    await expect(page.getByRole('navigation', { name: 'Services' })).toBeVisible();
    // Fonts differ between computers: leave room for wider ones.
    await page.addStyleTag({ content: '* { letter-spacing: 1px }' });
    const tabs = page.locator('.service-panel .tabs button');
    for (let i = 0; i < await tabs.count(); i++) {
      await tabs.nth(i).click();
      expect(await page.evaluate(() => document.documentElement.scrollWidth), `${name}, ${await tabs.nth(i).innerText()}`).toBeLessThanOrEqual(390);
    }
    await page.getByRole('button', { name: /compose\.yaml/ }).first().click();
    expect(await page.evaluate(() => document.documentElement.scrollWidth), `${name}, compose.yaml`).toBeLessThanOrEqual(390);
  }
});

test("e-mail addresses: a shared one is flagged until it is fixed, one in use is refused", async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/users');
  const shared = page.locator('.alert', { hasText: 'Shared e-mail addresses' });
  await expect(shared).toContainText('Léa, Marc');
  await expect(page.locator('.badge', { hasText: 'shared' })).toHaveCount(2);
  // An Invite cannot take an address in use, whatever its case.
  await page.getByRole('button', { name: 'Invite someone' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Username').fill('zoe');
  await dialog.getByLabel('E-mail').fill('ADMIN@mars.example');
  await dialog.getByRole('button', { name: 'Create the Invite' }).click();
  await expect(dialog.getByText('email: is already used by another User')).toBeVisible();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  // Marc's name can be changed as he is; another address clears both flags.
  await shared.getByRole('link', { name: 'Marc' }).click();
  await expect(page.getByText('Another User has the same address')).toBeVisible();
  await page.getByLabel('Display name').fill('Marc B.');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Marc B.' })).toBeVisible();
  // Apps may know them by their address: another one needs a step-up. Given up,
  // nothing is saved and what was typed stays.
  const stepUp = page.getByRole('dialog').filter({ hasText: "Confirm it's you" });
  await expect(stepUp).toHaveCount(0);
  await page.getByLabel('Display name').fill('Marc C.');
  await page.getByLabel('E-mail').fill('marc@mars.example');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(stepUp).toBeVisible();
  await stepUp.getByRole('button', { name: 'Close' }).click();
  await expect(stepUp).toHaveCount(0);
  await expect(page.getByLabel('E-mail')).toHaveValue('marc@mars.example');
  await expect(page.getByLabel('Display name')).toHaveValue('Marc C.');
  await expect(page.getByRole('heading', { name: 'Marc B.' })).toBeVisible();
  await expect(page.getByText('Another User has the same address')).toBeVisible();
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await confirmIdentity(page);
  await expect(page.getByRole('heading', { name: 'Marc C.' })).toBeVisible();
  await expect(page.getByText('Another User has the same address')).toHaveCount(0);
  await page.getByRole('link', { name: 'Users', exact: true }).first().click();
  await expect(page.getByText('marc@mars.example')).toBeVisible();
  await expect(shared).toHaveCount(0);
  await expect(page.locator('.badge', { hasText: 'shared' })).toHaveCount(0);
  await page.goto('./#/audit');
  await expect(page.getByText('e-mail: Lea@mars.example → marc@mars.example')).toBeVisible();
  expect(problems).toEqual([]);
});

test('an OIDC client is created, its secret is shown once, and it is deleted', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  const problems = watch(page);
  await page.goto('./#/oidc-clients');
  // The samples, with their access and state.
  await expect(page.getByRole('row', { name: /Immich/ })).toContainText('Restricted family, admin');
  await expect(page.getByRole('row', { name: /Immich/ }).getByText('On', { exact: true })).toBeVisible();
  await expect(page.getByRole('row', { name: /Grafana/ }).getByText('Off', { exact: true })).toBeVisible();
  await expect(page.getByRole('row', { name: /Grafana/ })).toContainText('Any User');

  await page.getByRole('button', { name: 'New client' }).click();
  const form = page.getByRole('dialog').filter({ hasText: 'New OIDC client' });
  const clientID = form.getByLabel('Client ID');
  // The ID follows the name until it is edited.
  await form.getByLabel('Name', { exact: true }).fill('Ma Médiathèque');
  await expect(clientID).toHaveValue('ma-mediatheque');
  await clientID.fill('grafana');
  await form.getByLabel('Name', { exact: true }).fill('Forgejo');
  await expect(clientID).toHaveValue('grafana');
  await form.getByLabel('Domain').selectOption('valles.example');
  const callback = form.getByLabel('Callback address 1');
  await callback.fill('https://*.valles.example/callback');
  await form.getByRole('button', { name: 'Create client' }).click();
  await confirmIdentity(page);
  // Refusals show next to their field, with the reason.
  await expect(form.getByRole('group', { name: 'Callback addresses' }).getByRole('alert')).toHaveText('"https://*.valles.example/callback" must be an exact address: wildcards (*) are refused');
  await callback.fill('https://git.valles.example/user/oauth2/marineris/callback');
  await form.getByRole('button', { name: 'Create client' }).click();
  await expect(form.getByRole('alert')).toHaveText('another client already has this ID');
  await expect(clientID).toHaveAttribute('aria-invalid', 'true');
  await clientID.fill('forgejo');
  await form.getByRole('button', { name: 'Create client' }).click();

  const setup = page.getByRole('dialog').filter({ hasText: 'Set up Forgejo' });
  await expect(setup.getByLabel('Issuer', { exact: true })).toHaveValue('https://auth.valles.example');
  await expect(setup.getByLabel('Client ID', { exact: true })).toHaveValue('forgejo');
  await expect(setup).toContainText('will not be shown again');
  await expect(setup).toContainText('unless they turn on “Remember Consent”');
  const secret = await setup.getByLabel('Client secret', { exact: true }).inputValue();
  expect(secret).toMatch(/^[\w-]{43}$/);
  await setup.getByRole('button', { name: 'Copy Client secret' }).click();
  await expect(page.getByText('Client secret copied')).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(secret);
  await setup.getByRole('button', { name: 'Done' }).click();

  // Opened again: the same values, without the secret.
  const row = page.getByRole('row', { name: /Forgejo/ });
  await row.getByRole('button', { name: 'Instructions' }).click();
  await expect(setup.getByLabel('Issuer', { exact: true })).toHaveValue('https://auth.valles.example');
  await expect(setup.getByLabel('Client secret', { exact: true })).toHaveCount(0);
  await expect(setup).toContainText('cannot be shown again');
  await setup.getByRole('button', { name: 'Done' }).click();

  let question = '';
  page.once('dialog', (d) => {
    question = d.message();
    d.accept();
  });
  await row.getByRole('button', { name: 'Delete' }).click();
  await expect(row).toHaveCount(0);
  expect(question).toContain('Delete the OIDC client Forgejo?');
  await page.goto('./#/audit');
  await expect(page.getByText('oidc_client.delete')).toBeVisible();
  expect(problems).toEqual([]);
});

test('an OIDC client is created from a preset, with the steps to follow in its app', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  const problems = watch(page);
  await page.goto('./#/oidc-clients');
  await page.getByRole('button', { name: 'New client' }).click();
  const form = page.getByRole('dialog').filter({ hasText: 'New OIDC client' });
  const preset = form.getByLabel('Preset');
  const address = form.getByLabel('Address of the app');
  const callback = (n) => form.getByLabel(`Callback address ${n}`);
  const options = form.locator('summary');
  await expect(preset.locator('option:checked')).toHaveText('None (any other app)');
  await expect(address).toHaveCount(0);

  // The address typed gives the Callback addresses, the mobile app's included.
  await preset.selectOption('Immich');
  await expect(form).toContainText('Immich needs an e-mail address for each User');
  await expect(form.getByLabel('Name', { exact: true })).toHaveValue('Immich');
  await address.fill('pictures.valles.example/');
  await expect(callback(1)).toHaveValue('https://pictures.valles.example/auth/login');
  await expect(callback(2)).toHaveValue('https://pictures.valles.example/user-settings');
  await expect(callback(3)).toHaveValue('app.immich:///oauth-callback');
  await expect(form.getByLabel('Domain')).toHaveValue('2');
  await expect(options).toContainText('client_secret_post');

  // Another preset replaces them, and a route gives the address.
  await preset.selectOption('Paperless-ngx');
  await expect(callback(1)).toHaveValue('https://pictures.valles.example/accounts/oidc/marineris/login/callback/');
  await expect(callback(2)).toHaveCount(0);
  await expect(options).not.toContainText('client_secret_post');
  await form.getByLabel('Route of the app').selectOption({ label: 'docs (https://docs.valles.example)' });
  await expect(address).toHaveCount(0);
  await expect(callback(1)).toHaveValue('https://docs.valles.example/accounts/oidc/marineris/login/callback/');
  // What is edited stays.
  await form.getByLabel('Name', { exact: true }).fill('Papers');
  await preset.selectOption('Immich');
  await expect(form.getByLabel('Name', { exact: true })).toHaveValue('Papers');
  await preset.selectOption('Paperless-ngx');
  await form.getByRole('button', { name: 'Create client' }).click();
  await confirmIdentity(page);

  // The app's own names, with the values to paste.
  const setup = page.getByRole('dialog').filter({ hasText: 'Set up Papers' });
  const providers = setup.getByRole('textbox', { name: 'PAPERLESS_SOCIALACCOUNT_PROVIDERS' });
  await expect(setup.getByRole('textbox', { name: 'PAPERLESS_URL' })).toHaveValue('https://docs.valles.example');
  await expect(setup).toContainText('will not be shown again');
  const app = JSON.parse(await providers.inputValue()).openid_connect.APPS[0];
  expect(app).toMatchObject({ client_id: 'papers', settings: { server_url: 'https://auth.valles.example' } });
  expect(app.secret).toMatch(/^[\w-]{43}$/);
  await setup.getByRole('button', { name: 'Copy PAPERLESS_SOCIALACCOUNT_PROVIDERS' }).click();
  await expect(page.getByText('PAPERLESS_SOCIALACCOUNT_PROVIDERS copied')).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain(app.secret);
  await setup.getByRole('button', { name: 'Done' }).click();

  // Opened again: the same steps, without the secret.
  await page.getByRole('row', { name: /Papers/ }).getByRole('button', { name: 'Instructions' }).click();
  await expect(setup.getByRole('textbox', { name: 'PAPERLESS_URL' })).toHaveValue('https://docs.valles.example');
  expect(JSON.parse(await providers.inputValue()).openid_connect.APPS[0].secret).toBe('CLIENT_SECRET');
  await expect(setup).toContainText('Put the Client secret in place of CLIENT_SECRET');
  await expect(setup.getByRole('button', { name: 'Replace the secret' })).toBeVisible();
  await setup.getByRole('button', { name: 'Done' }).click();

  // Immich names the admitted Users it gets no e-mail for: Léa shares theirs.
  const immich = page.getByRole('row', { name: /Immich/ });
  await expect(immich.getByText('e-mail missing')).toBeVisible();
  await immich.getByRole('button', { name: 'Instructions' }).click();
  const photos = page.getByRole('dialog').filter({ hasText: 'Set up Immich' });
  await expect(photos).toContainText('gets none for: lea.');
  await expect(photos.getByRole('textbox', { name: 'issuer_url' })).toHaveValue('https://auth.mars.example');
  await photos.getByRole('link', { name: 'Users' }).click();
  await expect(page.getByRole('row', { name: /lea/ }).first()).toBeVisible();
  expect(problems).toEqual([]);
});

test('an OIDC client is Restricted to Users and Groups, whose pages list it', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/oidc-clients');
  await page.getByRole('button', { name: 'New client' }).click();
  const form = page.getByRole('dialog').filter({ hasText: 'New OIDC client' });
  await form.getByLabel('Name', { exact: true }).fill('Paperless');
  await form.getByLabel('Callback address 1').fill('https://paper.mars.example/callback');
  const allow = page.getByRole('group', { name: 'Allow-list' });
  await expect(allow).toHaveCount(0);
  await form.getByLabel('Who may sign in').selectOption('restricted');
  // With no one, it is refused, next to the field.
  await form.getByRole('button', { name: 'Create client' }).click();
  await confirmIdentity(page);
  await expect(allow.getByRole('alert')).toHaveText('a Restricted client admits at least one User or Group');
  const search = allow.getByRole('combobox', { name: 'Allow-list' });
  await search.fill('fri');
  await allow.getByRole('option', { name: 'Group friends' }).click();
  await form.getByRole('button', { name: 'Create client' }).click();
  await page.getByRole('dialog').filter({ hasText: 'Set up Paperless' }).getByRole('button', { name: 'Done' }).click();
  const row = page.getByRole('row', { name: /Paperless/ });
  await expect(row).toContainText('Restricted friends');

  // Léa is added, and the audit log has the old and new access.
  await row.getByRole('button', { name: 'Edit' }).click();
  const access = page.getByRole('dialog').filter({ hasText: 'Edit Paperless' });
  await expect(allow.getByRole('button', { name: 'Remove friends' })).toBeVisible();
  await search.fill('lea');
  await allow.getByRole('option', { name: /^User Léa/ }).click();
  await access.getByRole('button', { name: 'Save' }).click();
  await expect(row).toContainText('Restricted friends, lea');
  await page.goto('./#/audit');
  await expect(page.getByText('client ID paperless; access: Restricted to Group friends → Restricted to Group friends, User lea')).toBeVisible();

  // The pages of a User and of a Group.
  await page.goto('./#/users/2');
  const clients = page.locator('.card', { has: page.getByRole('heading', { name: 'OIDC clients' }) });
  await expect(clients.locator('p', { hasText: 'Paperless' })).toContainText('directly');
  await expect(clients.locator('p', { hasText: 'Immich' })).toContainText('through family');
  await expect(clients.locator('p', { hasText: 'Grafana' })).toContainText('open to any User');
  await page.goto('./#/groups');
  const card = page.locator('.card', { has: page.getByRole('heading', { name: 'friends', exact: true }) });
  await expect(card).toContainText('May sign in to Paperless');

  // Without its last entry, it admits nobody and is flagged.
  await page.goto('./#/oidc-clients');
  await row.getByRole('button', { name: 'Edit' }).click();
  await allow.getByRole('button', { name: /^Remove Léa/ }).click();
  await access.getByRole('button', { name: 'Save' }).click();
  await expect(row).not.toContainText('lea');
  await page.goto('./#/groups');
  page.once('dialog', (d) => d.accept());
  await card.getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByText('Group friends deleted')).toBeVisible();
  await page.goto('./#/oidc-clients');
  await expect(row.getByText('Restricted', { exact: true })).toBeVisible();
  await expect(row.getByText('empty Allow-list')).toBeVisible();

  // It can be renamed as it is: the access was not touched.
  await row.getByRole('button', { name: 'Edit' }).click();
  await access.getByLabel('Name', { exact: true }).fill('Paperless archive');
  await access.getByRole('button', { name: 'Save' }).click();
  await expect(row).toContainText('Paperless archive');
  await expect(row.getByText('empty Allow-list')).toBeVisible();
  await expect(access).toHaveCount(0);

  // Open to any User again.
  await row.getByRole('button', { name: 'Edit' }).click();
  await access.getByLabel('Who may sign in').selectOption('authelia');
  await access.getByRole('button', { name: 'Save' }).click();
  await expect(row).toContainText('Any User');
  expect(problems).toEqual([]);
});

test('an OIDC client is changed, turned off and on, and given a new secret', async ({ page }) => {
  const problems = watch(page);
  const questions = [];
  page.on('dialog', (d) => {
    questions.push(d.message());
    d.accept();
  });
  await page.goto('./#/oidc-clients');
  const row = page.getByRole('row', { name: /immich/ });

  // The name and the domain: no step-up. The client ID stays.
  await row.getByRole('button', { name: 'Edit' }).click();
  const form = page.getByRole('dialog').filter({ hasText: 'Edit Immich' });
  await expect(form.getByLabel('Client ID')).not.toBeEditable();
  await form.getByLabel('Name', { exact: true }).fill('Photos');
  await expect(form.getByLabel('Client ID')).toHaveValue('immich');
  await form.getByLabel('Domain').selectOption('valles.example');
  await form.getByRole('button', { name: 'Save' }).click();
  await expect(form).toHaveCount(0);
  await expect(row).toContainText('Photos');
  await expect(row).toContainText('valles.example');

  // The Callback addresses need one; giving it up saves nothing.
  await row.getByRole('button', { name: 'Edit' }).click();
  const again = page.getByRole('dialog').filter({ hasText: 'Edit Photos' });
  await again.getByLabel('Name', { exact: true }).fill('Pictures');
  await again.getByLabel('Callback address 1').fill('https://photos.valles.example/auth/login');
  await again.getByRole('button', { name: 'Save' }).click();
  const stepUp = page.getByRole('dialog').filter({ hasText: "Confirm it's you" });
  await stepUp.getByRole('button', { name: 'Close' }).click();
  await expect(stepUp).toHaveCount(0);
  await expect(again).toBeVisible();
  await expect(row).toContainText('Photos');
  // The addresses are saved first: when the rest is refused, the form says so.
  const kept = again.getByText('The new Callback addresses are already saved');
  await again.getByLabel('Name', { exact: true }).fill('');
  await again.getByRole('button', { name: 'Save' }).click();
  await confirmIdentity(page);
  await expect(again.getByText('must be 1-64 characters')).toBeVisible();
  await expect(kept).toBeInViewport();
  await again.getByLabel('Name', { exact: true }).fill('Pictures');
  await again.getByRole('button', { name: 'Save' }).click();
  await expect(again).toHaveCount(0);
  await expect(row).toContainText('Pictures');

  // Off and on; only turning off asks.
  await row.getByRole('button', { name: 'Turn off' }).click();
  await expect(row.getByText('Off', { exact: true })).toBeVisible();
  await row.getByRole('button', { name: 'Turn on' }).click();
  await expect(row.getByText('On', { exact: true })).toBeVisible();
  expect(questions).toHaveLength(1);
  expect(questions[0]).toContain('Turn off the OIDC client Pictures?');

  // The new secret is shown once.
  await row.getByRole('button', { name: 'Instructions' }).click();
  const setup = page.getByRole('dialog').filter({ hasText: 'Set up Pictures' });
  await expect(setup).toContainText('https://photos.valles.example/auth/login');
  await setup.getByRole('button', { name: 'Replace the secret' }).click();
  await expect(setup.getByLabel('Client secret', { exact: true })).toHaveValue(/^[\w-]{43}$/);
  expect(questions[1]).toContain('until you paste the new one into it');
  await setup.getByRole('button', { name: 'Done' }).click();
  await row.getByRole('button', { name: 'Instructions' }).click();
  await expect(setup.getByLabel('Client secret', { exact: true })).toHaveCount(0);
  await setup.getByRole('button', { name: 'Done' }).click();

  await page.goto('./#/audit');
  await expect(page.getByText('client ID immich; name: Immich → Photos; domain: mars.example → valles.example')).toBeVisible();
  for (const action of ['callbacks', 'disable', 'enable', 'secret']) await expect(page.getByText(`oidc_client.${action}`, { exact: true })).toBeVisible();
  expect(problems).toEqual([]);
});

test('an OIDC client has a type, chosen once, and options', async ({ page }) => {
  const problems = watch(page);
  await page.goto('./#/oidc-clients');
  await page.getByRole('button', { name: 'New client' }).click();
  const form = page.getByRole('dialog').filter({ hasText: 'New OIDC client' });
  const pkce = form.getByRole('checkbox', { name: 'Require PKCE' });
  const claims = form.getByRole('checkbox', { name: 'Include name, e-mail and Groups in the ID token' });
  const refresh = form.getByRole('checkbox', { name: 'Keep Users signed in' });
  const method = form.getByLabel('How the app sends its secret');
  // Folded, with what is chosen in a few words.
  const unfold = (dialog) => dialog.getByText('Type and options').click();
  await expect(form).toContainText('Type and options with a secret, PKCE');
  await expect(pkce).toBeHidden();
  await unfold(form);
  await expect(form.getByRole('radio', { name: 'With a secret' })).toBeChecked();
  await expect(pkce).toBeChecked();
  await expect(claims).not.toBeChecked();
  await expect(refresh).not.toBeChecked();
  await expect(method).toHaveValue('client_secret_basic');
  await expect(form).toContainText('asks Users for their Consent at each sign-in to the app');

  // A Public client: PKCE cannot be turned off, and there is no secret.
  await pkce.uncheck();
  await form.getByRole('radio', { name: 'Public client' }).check();
  await expect(pkce).toBeChecked();
  await expect(pkce).toBeDisabled();
  await expect(method).toHaveCount(0);
  await refresh.check();
  await form.getByLabel('Name', { exact: true }).fill('Phone app');
  await form.getByLabel('Callback address 1').fill('app.phone:///callback');
  await form.getByRole('button', { name: 'Create client' }).click();
  await confirmIdentity(page);
  const setup = page.getByRole('dialog').filter({ hasText: 'Set up Phone app' });
  await expect(setup).toContainText('A Public client has no Client secret');
  await expect(setup).toContainText('The app must use PKCE (S256).');
  await expect(setup).toContainText('It cannot be remembered');
  await expect(setup.getByLabel('Scopes', { exact: true })).toHaveValue('openid profile email groups offline_access');
  await expect(setup.getByLabel('Client secret', { exact: true })).toHaveCount(0);
  await expect(setup.getByRole('button', { name: 'Replace the secret' })).toHaveCount(0);
  await setup.getByRole('button', { name: 'Done' }).click();
  const phone = page.getByRole('row', { name: /Phone app/ });
  await expect(phone).toContainText('Public client');
  await phone.getByRole('button', { name: 'Edit' }).click();
  const edit = page.getByRole('dialog').filter({ hasText: 'Edit Phone app' });
  await expect(edit).toContainText('Type and options Public client, PKCE, Users kept signed in');
  await unfold(edit);
  await expect(edit).toContainText('Public client, without a secret. It cannot be changed.');
  await expect(edit.getByRole('radio')).toHaveCount(0);
  await expect(refresh).toHaveCount(0); // the other dialog is gone
  await expect(edit.getByRole('checkbox', { name: 'Keep Users signed in' })).toBeChecked();
  await edit.getByRole('button', { name: 'Cancel' }).click();

  // The options of a client with a secret change without a step-up.
  const immich = page.getByRole('row', { name: /Immich/ });
  await immich.getByRole('button', { name: 'Edit' }).click();
  const change = page.getByRole('dialog').filter({ hasText: 'Edit Immich' });
  await unfold(change);
  await change.getByRole('checkbox', { name: 'Require PKCE' }).uncheck();
  await change.getByRole('checkbox', { name: 'Include name, e-mail and Groups in the ID token' }).check();
  await change.getByLabel('How the app sends its secret').selectOption('client_secret_basic');
  await change.getByRole('button', { name: 'Save' }).click();
  await expect(change).toHaveCount(0);
  await immich.getByRole('button', { name: 'Instructions' }).click();
  const values = page.getByRole('dialog').filter({ hasText: 'Set up Immich' });
  await expect(values).toContainText('The app must send its secret with the client_secret_basic method.');
  await expect(values).toContainText('Groups in the ID token');
  await expect(values).toContainText('unless they turn on “Remember Consent”');
  await values.getByRole('button', { name: 'Done' }).click();
  await page.goto('./#/audit');
  await expect(page.getByText('client ID immich; PKCE: on → off; claims in the ID token: off → on; secret sent with: client_secret_post → client_secret_basic')).toBeVisible();
  await expect(page.getByText('client ID phone-app; Public client; domain mars.example; Callback addresses: app.phone:///callback; access: any User; refresh tokens: on')).toBeVisible();
  expect(problems).toEqual([]);
});

test('deleting an OIDC client asks to confirm, then for a step-up', async ({ page }) => {
  await page.goto('./#/oidc-clients');
  const row = page.getByRole('row', { name: /Grafana/ });
  page.once('dialog', (d) => d.dismiss());
  await row.getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  page.once('dialog', (d) => d.accept());
  await row.getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByRole('dialog').filter({ hasText: "Confirm it's you" })).toBeVisible();
  await expect(row).toBeVisible();
  await confirmIdentity(page);
  await expect(row).toHaveCount(0);
});

test('the OIDC clients page follows the domains and the certificate authority', async ({ page }) => {
  page.on('dialog', (d) => d.accept());
  await page.goto('./#/oidc-clients');
  const staging = page.getByText(/staging CA/);
  await expect(page.getByRole('row', { name: /Grafana/ })).toBeVisible();
  await expect(staging).toHaveCount(0);
  await page.goto('./#/settings');
  await page.getByRole('checkbox', { name: /staging/ }).check();
  await page.getByRole('button', { name: 'Save & apply' }).click();
  await expect(page.getByText('Settings saved and applied')).toBeVisible();
  // Grafana's domain is removed: its issuer goes with it.
  await page.goto('./#/routes');
  await page.getByRole('row', { name: /docs\.valles\.example/ }).getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByRole('row', { name: /docs\.valles\.example/ })).toHaveCount(0);
  await page.goto('./#/domains');
  await page.getByRole('row', { name: /valles\.example/ }).getByRole('button', { name: 'Remove' }).first().click();
  await expect(page.getByText('Domain valles.example removed')).toBeVisible();
  await page.goto('./#/oidc-clients');
  await expect(staging).toContainText('refuse');
  const row = page.getByRole('row', { name: /Grafana/ });
  await expect(row).toContainText('no domain');
  await row.getByRole('button', { name: 'Instructions' }).click();
  await expect(page.getByRole('dialog')).toContainText('has no issuer');
  await page.getByRole('button', { name: 'Done' }).click();
  // Editing gives it another domain.
  await row.getByRole('button', { name: 'Edit' }).click();
  await expect(page.getByLabel('Domain')).toHaveValue('');
  await page.getByLabel('Domain').selectOption('mars.example');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(row).toContainText('mars.example');
  // One domain left: nothing to choose.
  await page.getByRole('button', { name: 'New client' }).click();
  await expect(page.getByLabel('Name', { exact: true })).toBeVisible();
  await expect(page.getByLabel('Domain')).toHaveCount(0);
});

test('single sign-on is added from the route of the app, and follows what becomes of the route', async ({ page }) => {
  const problems = watch(page);
  const questions = [];
  page.on('dialog', (d) => {
    questions.push(d.message());
    d.accept();
  });
  const tile = async () => {
    await page.goto('./#/hub');
    await expect(page.getByRole('link', { name: /^Jellyfin/ })).toBeVisible();
    await expect(page.getByRole('link', { name: /^pictures/ })).toBeVisible();
  };
  await page.goto('./#/routes');
  await page.getByRole('button', { name: 'New route' }).click();
  const routeForm = page.getByRole('dialog').filter({ hasText: 'New route' });
  await routeForm.getByLabel('Container', { exact: true }).selectOption('whoami');
  await routeForm.getByLabel('Subdomain').fill('pictures');
  await routeForm.getByLabel('Name', { exact: true }).fill('pictures');
  await routeForm.getByRole('radio', { name: 'Restricted' }).check();
  const allow = page.getByRole('group', { name: 'Allow-list' });
  const pick = async (text, option) => {
    await allow.getByRole('combobox', { name: 'Allow-list' }).fill(text);
    await allow.getByRole('option', { name: option }).click();
  };
  await pick('admins', 'Group admins');
  await routeForm.getByRole('button', { name: 'Add single sign-on' }).click();

  // The form starts from the route, and shows both accesses.
  const form = page.getByRole('dialog').filter({ hasText: 'New OIDC client' });
  const route = form.getByLabel('Route of the app');
  const callback = form.getByLabel('Callback address 1');
  await expect(route.locator('option:checked')).toHaveText('pictures (https://pictures.mars.example)');
  await expect(form.getByLabel('Name', { exact: true })).toHaveValue('pictures');
  await expect(form.getByLabel('Client ID')).toHaveValue('pictures');
  await expect(callback).toHaveValue('https://pictures.mars.example/');
  await expect(form.getByLabel('Who may sign in')).toHaveValue('restricted');
  await expect(allow.getByRole('button', { name: 'Remove admins' })).toBeVisible();
  const routeAccess = page.getByRole('group', { name: 'Who may reach its route' });
  await expect(routeAccess).toContainText('Restricted admins');
  const note = 'usually cannot pass the portal';
  await expect(form).toContainText(note);
  // Another route fills it in again: a Public one gives any User, without the note.
  await route.selectOption({ label: 'docs (https://docs.valles.example)' });
  await expect(form.getByLabel('Name', { exact: true })).toHaveValue('docs');
  await expect(form.getByLabel('Domain')).toHaveValue('2');
  await expect(form.getByLabel('Who may sign in')).toHaveValue('authelia');
  await expect(routeAccess).toContainText('Public');
  await expect(form).not.toContainText(note);
  await route.selectOption({ label: 'pictures (https://pictures.mars.example)' });
  await callback.fill('https://pictures.mars.example/oauth/callback');
  await form.getByRole('button', { name: 'Create client' }).click();
  await confirmIdentity(page);
  const setup = page.getByRole('dialog').filter({ hasText: 'Set up pictures' });
  await expect(setup).toContainText(note);
  await setup.getByRole('button', { name: 'Done' }).click();
  const row = page.getByRole('row', { name: /pictures/ });
  await expect(row).toContainText('Route: pictures');
  await expect(row).not.toContainText('address mismatch');
  await tile();

  // The route has its client: no other one can take it.
  await page.goto('./#/oidc-clients');
  await page.getByRole('button', { name: 'New client' }).click();
  await expect(route.locator('option', { hasText: 'pictures' })).toHaveCount(0);
  await form.getByRole('button', { name: 'Cancel' }).click();

  // The client's access changes neither the route's nor the Hub: admin is no
  // longer admitted by the client, and keeps the tile.
  await row.getByRole('button', { name: 'Edit' }).click();
  const edit = page.getByRole('dialog').filter({ hasText: 'Edit pictures' });
  await pick('friends', 'Group friends');
  await allow.getByRole('button', { name: 'Remove admins' }).click();
  await expect(routeAccess).toContainText('Restricted admins');
  await edit.getByRole('button', { name: 'Save' }).click();
  await expect(row).toContainText('Restricted friends');
  await tile();

  // The route moves: the client is flagged, and says which address is wrong.
  await page.goto('./#/routes');
  await row.getByRole('button', { name: 'Edit' }).click();
  const routeEdit = page.getByRole('dialog').filter({ hasText: 'Edit route' });
  await expect(routeEdit).toContainText('signs its Users in with the OIDC client pictures');
  await routeEdit.getByLabel('Subdomain').fill('photos');
  await routeEdit.getByRole('button', { name: 'Save & apply' }).click();
  await expect(row).toContainText('photos.mars.example');
  await expect(row).toContainText('Restricted admins');
  await page.goto('./#/oidc-clients');
  await expect(row.getByText('address mismatch')).toBeVisible();
  await row.getByRole('button', { name: 'Edit' }).click();
  await expect(edit).toContainText('Not at the address of the route, https://photos.mars.example: https://pictures.mars.example/oauth/callback.');
  await edit.getByRole('button', { name: 'Cancel' }).click();

  // Deleting the route keeps the client, and says so.
  await page.goto('./#/routes');
  await row.getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByText('Its OIDC client pictures is kept, without a route')).toBeVisible();
  expect(questions.at(-1)).toContain('Its OIDC client pictures is kept');
  await page.goto('./#/oidc-clients');
  await expect(row).toBeVisible();
  await expect(row).not.toContainText('Route:');
  await expect(row).not.toContainText('address mismatch');
  expect(problems).toEqual([]);
});

test('the OIDC clients concerned are named before a deletion, a rename or a new portal subdomain', async ({ page }) => {
  const problems = watch(page);
  const questions = [];
  let answer = false;
  page.on('dialog', (d) => {
    questions.push(d.message());
    return answer ? d.accept() : d.dismiss();
  });
  const card = (name) => page.locator('.card', { has: page.getByRole('heading', { name, exact: true }) });

  // Deleting Léa: her accounts in the apps stay.
  await page.goto('./#/users/2');
  await page.getByRole('button', { name: 'Delete…' }).click();
  const deletion = page.getByRole('dialog').filter({ hasText: 'Delete lea' });
  await expect(deletion).toContainText('a later User with the same Username or e-mail could inherit it');
  await expect(deletion).toContainText('OIDC clients that admit them: Grafana, Immich.');
  await deletion.getByRole('button', { name: 'Cancel' }).click();

  // Renaming a Group names what admits its members, through it or not.
  await page.goto('./#/groups');
  const renaming = page.getByRole('dialog').filter({ hasText: 'New name' });
  await card('friends').getByRole('button', { name: 'Rename' }).click();
  await expect(renaming).toContainText('admit members of this Group: Grafana.');
  await renaming.getByRole('button', { name: 'Cancel' }).click();
  await card('family').getByRole('button', { name: 'Rename' }).click();
  await expect(renaming).toContainText('admit members of this Group: Grafana, Immich.');
  await renaming.getByLabel('New name').fill('home');
  await renaming.getByRole('button', { name: 'Rename' }).click();
  await expect(page.getByText('Group renamed to home')).toBeVisible();

  // Deleting it: Immich also admits admin, so it does not refuse everyone.
  await card('home').getByRole('button', { name: 'Delete' }).click();
  expect(questions.at(-1)).toContain('It leaves the Allow-list of the OIDC client: Immich.');
  expect(questions.at(-1)).not.toContain('Immich will refuse everyone');

  // Without admin, it would.
  await page.goto('./#/oidc-clients');
  await page.getByRole('row', { name: /Immich/ }).getByRole('button', { name: 'Edit' }).click();
  await page.getByRole('button', { name: 'Remove admin' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await page.goto('./#/groups');
  await card('home').getByRole('button', { name: 'Delete' }).click();
  expect(questions.at(-1)).toMatch(/Immich will refuse everyone until/);

  // Removing a domain.
  await page.goto('./#/domains');
  await page.getByRole('row', { name: /valles\.example/ }).getByRole('button', { name: 'Remove' }).first().click();
  expect(questions.at(-1)).toContain('OIDC clients on this domain: Grafana.');

  // The portal subdomain: refused, nothing is saved; accepted, it is.
  await page.goto('./#/settings');
  const save = page.getByRole('button', { name: 'Save & apply' });
  const asked = questions.length;
  await page.getByLabel('Authelia portal subdomain').fill('login');
  await save.click();
  await expect.poll(() => questions.length).toBe(asked + 1);
  expect(questions.at(-1)).toContain('OIDC clients concerned: Grafana, Immich.');
  await expect(page.getByText('Settings saved and applied')).toHaveCount(0);
  answer = true;
  await save.click();
  await expect(page.getByText('Settings saved and applied')).toBeVisible();
  expect(questions).toHaveLength(asked + 2);
  // Another setting does not ask.
  await page.getByLabel('Hub title').fill('Home');
  await save.click();
  await expect(page.getByLabel('Hub title')).toHaveValue('Home');
  expect(questions).toHaveLength(asked + 2);
  expect(problems).toEqual([]);
});

test('leaving the OIDC clients page before it has loaded does not lead back to it', async ({ page }) => {
  await page.goto('./#/account');
  await expect(page.getByRole('heading', { level: 1, name: 'Account' })).toBeVisible();
  await slowBy(page, 2);
  await page.getByRole('link', { name: 'OIDC clients', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'OIDC clients' })).toBeVisible();
  await page.getByRole('link', { name: 'Routes', exact: true }).click();
  await expect(page.getByRole('cell', { name: 'media.mars.example' })).toBeVisible();
  await page.waitForTimeout(1000); // the answers for the page left behind have arrived
  await expect(page.getByRole('heading', { level: 1, name: 'Routes' })).toBeVisible();
});
