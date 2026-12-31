// The Network shares that the static demo cannot mount, with the error of the server
// (internal/stacks/share_errors.go). A machine whose address is in 192.0.2.0/24, kept
// for examples, does not answer.
import { parseServices } from './compose.js';
import { volumesOf } from './policy.js';
import { listed, volumeOf } from './volumechanges.js';

// Docker's error for a volume of Docker, '' when it can be mounted.
function errorOf(v) {
  const { kind, address = '' } = listed([v])[0].share ?? {};
  if (!/^(\/\/)?192\.0\.2\.\d+[:/]/.test(address)) return '';
  const folder = `/var/lib/docker/volumes/${v.name}/_data`;
  const why = kind === 'SMB' ? 'operation now in progress' : 'connection timed out';
  return `The Network share "${v.name}" (${address}) cannot be mounted: the machine does not answer. Check that it is on, that the address is the right one, and that no firewall is in the way.\n`
    + `Docker's answer: Error response from daemon: error while mounting volume '${folder}': failed to mount local volume: mount ${v.options.device}:${folder}: ${why}`;
}

// The services of a stack, all or only these, that cannot start for such a share:
// { service, volume, error }.
export function notMounted(volumes, s, only) {
  const declared = volumesOf(s);
  return parseServices(s.compose).filter((d) => !only || only.includes(d.name)).flatMap((d) => {
    for (const { source } of d.mounts.filter((m) => m.type === 'volume')) {
      const has = declared.filter((v) => v.key === source).map((v) => volumeOf(volumes, s.name, v))[0];
      const error = has ? errorOf(has) : '';
      if (error) return [{ service: d.name, volume: has.name, error }];
    }
    return [];
  });
}
