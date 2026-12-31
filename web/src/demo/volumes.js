// The volumes of the static demo: which are Network shares
// (internal/stacks/share_address.go), and those that go with a stack
// (internal/stacks/shared_volumes.go).
import { isReadable, maskOptions, volumesOf } from './policy.js';
import { readNFS } from './shares.js';
import { isIPv6 } from './sharechecks.js';

const plainServer = (s) => /^[a-z0-9]([\w.-]*[a-z0-9])?$/i.test(s) || (/^[\da-f:.]+$/i.test(s) && s.split(':').length > 2);

// The share that a volume is: its kind, and its address without a doubt.
export function shareIn({ driver, options }) {
  if (driver && driver !== 'local') return undefined;
  const { type, o = '', device = '' } = maskOptions(options ?? {});
  const list = String(o).split(',');
  const kind = { nfs: 'NFS', nfs4: 'NFS', cifs: 'SMB' }[type];
  if (!kind || list.includes('bind') || list.includes('rbind')) return undefined;
  const values = (...names) => list.map((x) => x.split('=')).filter(([k]) => names.includes(k.trim().toLowerCase())).map(([, ...v]) => v.join('='));
  const servers = values('addr', ...(kind === 'SMB' ? ['ip'] : []));
  let address = '';
  if (kind === 'NFS') {
    const { server, folder } = readNFS({ type, o: String(o), device }) ?? {};
    if (server && plainServer(server)) address = `${isIPv6(server) ? `[${server}]` : server}:${folder}`;
  } else {
    const [, host, folder] = /^\/\/([^/\\]+)((?:\/[^/\\]+)+)\/?$/.exec(device) ?? [];
    const server = servers[0] ?? host;
    if (host && servers.length < 2 && plainServer(server) && !values('unc', 'source', 'prefixpath').length) address = `//${server}${folder}`;
  }
  return { kind, ...(address ? { address } : {}) };
}

// The volumes that go with a stack deleted with them, and those that stay for
// another one.
export function stackVolumes(db, name) {
  const others = db.stacks.filter((s) => s.name !== name);
  const [going, kept] = [[], []];
  for (const v of db.volumes.filter((x) => x.stack === name && !x.system)) {
    const user = others.find((s) => volumesOf(s).some((x) => x.name === v.name));
    const unread = !user && others.find((s) => !isReadable(s.compose, s.env));
    if (user || unread) kept.push({ name: v.name, stack: (user || unread).name, ...(unread ? { unread: true } : {}) });
    else going.push(v);
  }
  return { going, kept };
}
