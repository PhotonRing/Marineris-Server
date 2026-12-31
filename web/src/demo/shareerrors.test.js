import test from 'node:test';
import assert from 'node:assert/strict';
import { volumesOf } from './policy.js';
import { shareError } from './shareerrors.js';
import { missingVolumes } from './volumechanges.js';

const stack = (options) => ({ name: 's', env: 'P=Zebra1', compose: `services:\n  a:\n    image: x\n    volumes: ["films:/films"]\n  b:\n    image: x\nvolumes:\n  films:\n    driver_opts: ${options}\n` });
const says = (options, only) => {
  const s = stack(options);
  return shareError(missingVolumes([], 's', volumesOf(s), ''), s, only);
};

test('only a machine of the example addresses does not answer', () => {
  const nfs = '{type: nfs, o: "addr=192.0.2.10,nfsvers=4", device: ":/films"}';
  const smb = '{type: cifs, o: "username=u,password=${P}", device: "//192.0.2.10/films"}';
  assert.match(says(nfs), /^The Network share "s_films" \(192\.0\.2\.10:\/films\) cannot be mounted: the machine does not answer\..*\nDocker's answer: .*: connection timed out$/);
  assert.match(says(smb), /^The Network share "s_films" \(\/\/192\.0\.2\.10\/films\).*\n.*: operation now in progress$/);
  assert.doesNotMatch(says(smb), /Zebra1/);
  assert.equal(says(nfs, ['b']), '');
  assert.equal(says(nfs.replace('192.0.2.10', '192.168.1.10')), '');
  assert.equal(says('{type: nfs, o: "addr=nas,nfsvers=4", device: ":/films"}'), '');
});
