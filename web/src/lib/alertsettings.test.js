import { test } from 'node:test';
import assert from 'node:assert/strict';
import { emailState, formOf, serviceOptions, settingsBody, thresholdHelp } from './alertsettings.js';

const settings = {
  types: [{ id: 'disk_full', on: true }, { id: 'memory_full', on: false }, { id: 'dns_profile', on: true }],
  disk_percent: 90, memory_percent: 95, left_out: ['blog/app'], critical_to: ['email'], warning_to: [],
};

test('the form sends what it shows, and not the threshold of a type that is off', () => {
  const form = formOf(settings);
  form.disk_percent = '80';
  form.on.dns_profile = false;
  assert.deepEqual(settingsBody(form), { types: { disk_full: true, memory_full: false, dns_profile: false }, disk_percent: 80, left_out: ['blog/app'], critical_to: ['email'], warning_to: [] });
  // Emptied, it is refused by the server.
  form.disk_percent = null;
  assert.equal(settingsBody(form).disk_percent, 0);
  assert.deepEqual(settings.left_out, ['blog/app']);
});

test('the help of a threshold says when a full disk is critical', () => {
  const limits = { min: 50, max: 99 };
  assert.equal(thresholdHelp('memory_full', 97, limits), '50 to 99 %');
  assert.equal(thresholdHelp('disk_full', 95, limits), '50 to 99 %. The Alert is critical from 95 %.');
  assert.equal(thresholdHelp('disk_full', 96, limits), '50 to 99 %. The Alert is critical from the start.');
});

test('a service is offered with its stack', () => {
  assert.deepEqual(serviceOptions([
    { id: 'blog/app', stack: 'blog', name: 'app', gone: false },
    { id: 'job', stack: '', name: 'job', gone: false },
    { id: 'wiki/db', stack: 'wiki', name: 'db', gone: true },
  ]), [
    { value: 'blog/app', label: 'app of blog', hint: '' },
    { value: 'job', label: 'job', hint: 'in no stack' },
    { value: 'wiki/db', label: 'db of wiki', hint: 'no container now' },
  ]);
});

test('the page says whether e-mail can go out, and why not', () => {
  const none = emailState({ problem: 'no_server_email', recipients: 0 });
  assert.equal(none.works, false);
  assert.match(none.text, /has no Server e-mail/);
  assert.equal(none.page.path, '/proxy');
  assert.equal(emailState({ problem: 'all_opted_out', recipients: 0 }).page.path, '/account');
  assert.deepEqual(emailState({ problem: 'of a later version', recipients: 0 }), { works: false, text: 'No e-mail can go out.' });
  assert.equal(emailState({ recipients: 1 }).text, 'E-mails go to 1 Administrator.');
  assert.equal(emailState({ recipients: 2 }).text, 'E-mails go to 2 Administrators.');
  assert.match(emailState({ recipients: 1, to_certificates: true }).text, /address of the certificates/);
});
