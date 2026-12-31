import test from 'node:test';
import assert from 'node:assert/strict';
import { hasNetworkShare } from './sharewait.js';

test('a file with a Network share is told from the others', () => {
  for (const [compose, want] of [
    ['volumes:\n  a:\n    driver_opts:\n      type: nfs\n', true],
    ['volumes:\n  a:\n    driver_opts: {type: "nfs4", o: x}\n', true],
    ["volumes: {a: {driver_opts: {o: x, 'type': 'cifs'}}}", true],
    ['volumes:\n  a:\n    driver_opts: {type: tmpfs}\n', false],
    ['services:\n  a:\n    volumes: [{type: volume, source: nfs, target: /x}]\n', false],
    ['  # type: nfs\n', false],
    ['services:\n  a:\n    environment: {mytype: nfs}\n', false],
    [undefined, false],
  ]) assert.equal(hasNetworkShare(compose), want, compose);
});
