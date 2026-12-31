// The demo reads the mounts and the Network shares of a file as the server does: the
// Go tests record what it reads (go test ./internal/stacks -run GoldenReaders -update-golden).
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { parseServices } from './compose.js';
import { volumesOf } from './policy.js';
import { sharesOf } from './shares.js';
import { shareIn } from './volumes.js';

const recorded = JSON.parse(readFileSync(new URL('../../../internal/stacks/testdata/readers.golden.json', import.meta.url), 'utf8'));

// What the server leaves out of its answer.
const plain = (mount) => Object.fromEntries(Object.entries(mount).filter(([k, v]) => v || !['size', 'mode', 'no_size', 'text'].includes(k)));

test('the mounts and the shares of a file, as the server reads them', async (t) => {
  assert.ok(recorded.length > 100);
  for (const { compose, env = '', mounts, shares, volume } of recorded) {
    await t.test(compose, () => {
      const services = parseServices(compose);
      if (mounts) return assert.deepEqual(services[0].mounts.map(plain), mounts);
      assert.deepEqual(sharesOf(compose, services, env), shares ?? []);
      assert.deepEqual(shareIn(volumesOf({ name: 'x', compose, env })[0]), volume);
    });
  }
});
