// The same cases are in internal/stacks/smb_test.go.
import test from 'node:test';
import assert from 'node:assert/strict';
import { editShares, sharesOf } from './shares.js';
import { readEnv } from './policy.js';
import { envFileReaders } from './smb.js';

const file = 'services:\n  app:\n    image: x\n';
const films = { name: 'films', kind: 'SMB', new: true, server: 'nas', folder: 'films', user: 'media', password: 'Zebra1', uid: '1000', gid: '100', read_only: false, options: '' };
const written = (o, device = '//nas/films') => `services:\n  app:\n    image: x\nvolumes:\n  films:\n    driver_opts:\n      type: cifs\n      o: "${o}"\n      device: "${device}"\n`;
const open = (compose, env) => sharesOf(compose, [], env)[0];

test('a new share, its password in .env', () => {
  const { compose, env } = editShares(file, [{ ...films, read_only: true, options: 'vers=3.0' }], '# mine\nTZ=x');
  assert.equal(compose, `${file}volumes:
  films:
    driver: local
    driver_opts:
      type: cifs
      o: "username=media,password=\${FILMS_PASSWORD},uid=1000,gid=100,ro,nosuid,nodev,vers=3.0"
      device: "//nas/films"
`);
  assert.equal(env, '# mine\nTZ=x\nFILMS_PASSWORD="Zebra1"\n');
  const share = open(compose, env);
  assert.deepEqual([share.editable, share.user, share.uid, share.gid, share.has_password, share.password_in_file, 'password' in share], [true, 'media', '1000', '100', true, false, false]);
  assert.deepEqual(editShares(compose, [share], env), { compose, env });
  assert.match(editShares(file, [{ ...films, server: 'fd00::2' }]).compose, /"addr=fd00::2,username.*\n.*"\/\/\[fd00::2\]\/films"/);
});

test('a password is kept as typed, each comma doubled', () => {
  for (const [typed, want] of [['  two words ', '  two words '], ['it\'s "$x#\\', 'it\'s "$x#\\'], ['a"$b', 'a"$b'], [',a,,b,', ',,a,,,,b,,']]) {
    assert.equal(readEnv(editShares(file, [{ ...films, password: typed }]).env).FILMS_PASSWORD, want);
  }
});

test('a password is replaced where it is, or moves out of the file', () => {
  const byVariable = written('username=u,password=${SMB},uid=1');
  assert.deepEqual(editShares(byVariable, [{ ...open(byVariable), password: 'new' }], 'A=1\nSMB=old\nB=2'), { compose: byVariable, env: 'A=1\nSMB="new"\nB=2' });
  const used = byVariable.replace('image: x', 'image: x\n    user: "${SMB}"');
  assert.equal(editShares(used, [{ ...open(used), password: 'new' }], 'SMB=old').env, 'SMB=old\nFILMS_PASSWORD="new"\n');
  const inFile = written('username=u,pass=Zebra1,,Tail2,uid=1');
  assert.deepEqual([open(inFile).has_password, open(inFile).password_in_file, JSON.stringify(open(inFile)).includes('Zebra1')], [true, true, false]);
  assert.deepEqual(editShares(inFile, [{ ...open(inFile), password: 'new' }], 'FILMS_PASSWORD=x'), { compose: written('username=u,pass=${FILMS_PASSWORD_2},uid=1,nosuid,nodev'), env: 'FILMS_PASSWORD=x\nFILMS_PASSWORD_2="new"\n' });
  assert.equal(editShares(inFile, [{ ...open(inFile), user: 'v' }]).compose, written('username=v,pass=Zebra1,,Tail2,uid=1,nosuid,nodev'));
});

test('a variable that a service receives with the whole of .env is left to it', () => {
  const byVariable = written('username=u,password=${SMB},uid=1');
  for (const [reader, want] of [
    ['web: {image: x, env_file: .env}', ['web']], ['web: {image: x, env_file: [a.env, ./x/../.env]}', ['web']],
    ['web: {image: x, env_file: [{path: ./.env, required: false}]}', ['web']], ['web: {image: x, label_file: .env}', ['web']],
    ['web: {image: x, pre_start: [{command: [a], env_file: .env}]}', ['web']],
    ['web: {image: x, extends: base}\n  base: {image: x, extends: {service: z}}\n  z: {env_file: .env}', ['base', 'web', 'z']],
    ['web: {image: x, env_file: x/.env}', []], ['web: {image: x, extends: web}', []], ['web: {image: x, environment: [A]}', []], ['web:', []],
  ]) {
    const compose = byVariable.replace('volumes:', `  ${reader}\nvolumes:`);
    assert.deepEqual(envFileReaders(compose), want, reader);
    const { env } = editShares(compose, [{ ...open(compose), password: 'new' }], 'SMB=old\n');
    assert.equal(env, want.length ? 'SMB=old\nFILMS_PASSWORD="new"\n' : 'SMB="new"\n', reader);
  }
  assert.deepEqual(envFileReaders('services: ['), []);
});

test('a share opens only when all of it is understood', () => {
  for (const [o, device] of [['guest'], ['username=u,password=a,,b,,,,c,vers=1.0'], ['username=u,uid=${PUID}', '//${NAS}/media$$'], ['addr=nas,username=u,password=p']]) assert.equal(open(written(o, device)).editable, true, o);
  for (const [o, device] of [['username=u', 'nas/films'], ['username=u', '//nas'], ['username=u', '//nas:445/x'], ['addr=n,username=u'], ['username=u,user=v'], ['username=u,password=a,tail'], ['username=u,uid=media'], ['username=u,suid'], ['username=u,password2=x']]) {
    const share = open(written(o, device));
    assert.deepEqual([share.editable, share.user, share.has_password], [false, '', false], o);
  }
});

test('a refused share names its field', () => {
  for (const [change, field] of [
    [{ folder: '' }, 'folder'], [{ folder: '/films' }, 'folder'], [{ folder: 'media$' }, 'folder'], [{ folder: '100%' }, 'folder'],
    [{ user: '' }, 'user'], [{ user: 'a,b' }, 'user'], [{ password: '' }, 'password'], [{ password: 'a\nb' }, 'password'], [{ password: 'a,ro' }, 'password'], [{ password: 'a,addr=x' }, 'password'],
    [{ uid: '' }, 'uid'], [{ uid: 'media' }, 'uid'], [{ gid: '' }, 'gid'], [{ options: 'pass=x' }, 'options'], [{ options: 'uid=0' }, 'options'],
  ]) assert.throws(() => editShares(file, [{ ...films, ...change }]), (err) => err.field === `shares.0.${field}`, JSON.stringify(change));
});
