// The Network shares that the static demo cannot mount, with the error of the server
// (internal/stacks/share_errors.go). A machine whose address is in 192.0.2.0/24, kept
// for examples, does not answer.
import { parseServices } from './compose.js';
import { volumesOf } from './policy.js';
import { listed } from './volumechanges.js';

// Docker's error for the first of these services with such a share, '' without one.
export function shareError(volumes, s, only) {
  const used = parseServices(s.compose).filter((d) => !only || only.includes(d.name)).flatMap((d) => d.mounts.filter((m) => m.type === 'volume').map((m) => m.source));
  const names = volumesOf(s).filter((v) => used.includes(v.key)).map((v) => v.name);
  for (const v of volumes.filter((x) => names.includes(x.name))) {
    const { kind, address = '' } = listed([v])[0].share ?? {};
    if (!/^(\/\/)?192\.0\.2\.\d+[:/]/.test(address)) continue;
    const folder = `/var/lib/docker/volumes/${v.name}/_data`;
    const why = kind === 'SMB' ? 'operation now in progress' : 'connection timed out';
    return `The Network share "${v.name}" (${address}) cannot be mounted: the machine does not answer. Check that it is on, that the address is the right one, and that no firewall is in the way.\n`
      + `Docker's answer: Error response from daemon: error while mounting volume '${folder}': failed to mount local volume: mount ${v.options.device}:${folder}: ${why}`;
  }
  return '';
}
