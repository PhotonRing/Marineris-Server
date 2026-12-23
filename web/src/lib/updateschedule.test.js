import test from 'node:test';
import assert from 'node:assert/strict';
import { changedSchedule, scheduleOf, zones } from './updateschedule.js';

const saved = { update_check_enabled: true, update_check_time: '04:00', update_check_zone: '', hub_title: 'Mars' };

test('the zone of the browser is proposed until one is saved, and saved with the form', () => {
  const form = scheduleOf(saved, 'Europe/Paris');
  assert.deepEqual(form, { enabled: true, time: '04:00', zone: 'Europe/Paris' });
  assert.deepEqual(changedSchedule(form, saved), { update_check_zone: 'Europe/Paris' });
  const chosen = { ...saved, update_check_zone: 'Asia/Tokyo' };
  assert.equal(scheduleOf(chosen, 'Europe/Paris').zone, 'Asia/Tokyo');
  assert.deepEqual(changedSchedule(scheduleOf(chosen, 'Europe/Paris'), chosen), {});
});

test('only what changed is sent', () => {
  const chosen = { ...saved, update_check_zone: 'UTC' };
  assert.deepEqual(changedSchedule({ enabled: false, time: '04:00', zone: 'UTC' }, chosen), { update_check_enabled: false });
});

test('UTC and the zone in force can be chosen, once each', () => {
  const list = zones('Asia/Calcutta');
  for (const zone of ['UTC', 'Asia/Calcutta', 'Europe/Paris']) assert.equal(list.filter((z) => z === zone).length, 1, zone);
});
