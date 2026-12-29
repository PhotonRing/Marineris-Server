import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mostUsed, totalOf } from './serviceuse.js';

const service = (name, cpu, memory, more = {}) => ({
  stack: 'media', name, running: true,
  cpu: { current: cpu, average: cpu, highest: cpu }, memory: { current: memory, average: memory, highest: memory },
  network: { in: 10, out: 1, elsewhere: null }, ...more,
});
const elsewhere = (e) => ({ network: { in: null, out: null, elsewhere: e } });

test('the five services that used the most, by processor or by memory', () => {
  const services = [service('a', 1, 60), service('b', 6, 10), service('c', 3, 30), service('d', null, 99), service('e', 5, null), service('f', 4, 40), service('g', 2, 50)];
  assert.deepEqual(mostUsed(services, 'cpu').map((s) => s.name), ['b', 'e', 'f', 'c', 'g']);
  assert.deepEqual(mostUsed(services, 'memory').map((s) => s.name), ['d', 'a', 'g', 'f', 'c']);
  assert.deepEqual(mostUsed([], 'cpu'), []);
});

test('the total of a stack counts its services that run', () => {
  const services = [service('a', 1, 100), service('b', 2, 200), service('stopped', null, null, { running: false }), service('a', 50, 5000, { stack: 'other' })];
  assert.deepEqual(totalOf(services, 'media'), { cpu: 3, memory: 300, network: { in: 20, out: 2 }, leftOut: [] });
  assert.equal(totalOf(services, 'nothing'), null);
  assert.equal(totalOf([services[2]], 'media'), null);
});

test('a figure that is not known for one service is not known for the stack', () => {
  const total = totalOf([service('a', 1, 100), service('b', null, 200, { network: { in: null, out: null, elsewhere: null } })], 'media');
  assert.deepEqual(total, { cpu: null, memory: 300, network: { in: null, out: null }, leftOut: [] });
});

test('a service without a network of its own is not counted as zero', () => {
  const server = service('server', 1, 1, elsewhere({ uses: 'server' }));
  const inside = service('inside', 1, 1, elsewhere({ uses: 'container', container: 'media-a-1', stack: 'media', service: 'a' }));
  const outside = service('outside', 1, 1, elsewhere({ uses: 'container', container: 'vpn', stack: 'tools', service: 'vpn' }));
  const gone = service('gone', 1, 1, elsewhere({ uses: 'container' }));
  const closed = service('closed', 1, 1, elsewhere({ uses: 'none' }));
  const total = totalOf([service('a', 1, 1), server, inside, outside, gone, closed], 'media');
  assert.deepEqual(total.network, { in: 10, out: 1 }); // once, though inside uses it too
  assert.deepEqual(total.leftOut, ['server', 'outside', 'gone']);
  assert.equal(total.cpu, 6);
  assert.equal(totalOf([server], 'media').network, null);
});
