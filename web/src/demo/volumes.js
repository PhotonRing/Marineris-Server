// The volumes of the static demo: those a deployment creates, which of them are
// Network shares (internal/stacks/share_address.go), and those that go with a
// stack (internal/stacks/shared_volumes.go).
import { isReadable, maskOptions, volumesOf } from './policy.js';

const plainServer = (s) => /^[a-z0-9]([\w.-]*[a-z0-9])?$/i.test(s) || (/^[\da-f:.]+$/i.test(s) && s.split(':').length > 2);

// The share that driver options make: its kind, and its address without a doubt.
export function shareIn(options) {
  const { type, o = '', device = '' } = maskOptions(options ?? {});
  const list = String(o).split(',');
  const kind = { nfs: 'NFS', nfs4: 'NFS', cifs: 'SMB' }[type];
  if (!kind || list.includes('bind') || list.includes('rbind')) return undefined;
  const values = (...names) => list.map((x) => x.split('=')).filter(([k]) => names.includes(k.trim().toLowerCase())).map(([, ...v]) => v.join('='));
  const servers = values('addr', ...(kind === 'SMB' ? ['ip'] : []));
  let address = '';
  if (kind === 'NFS') {
    const at = device.indexOf(':/');
    const server = servers[0]?.includes(':') ? `[${servers[0]}]` : servers[0];
    if (at >= 0 && servers.length === 1 && plainServer(servers[0])) address = `${server}:${device.slice(at + 1)}`;
  } else {
    const [, host, folder] = /^\/\/([^/\\]+)((?:\/[^/\\]+)+)\/?$/.exec(device) ?? [];
    const server = servers[0] ?? host;
    if (host && servers.length < 2 && plainServer(server) && !values('unc', 'source', 'prefixpath').length) address = `//${server}${folder}`;
  }
  return { kind, ...(address ? { address } : {}) };
}

// The volumes of its file that the deployment of a stack creates.
export function newVolumes(db, stack) {
  return volumesOf(stack).filter((v) => !v.external && !db.volumes.some((x) => x.name === v.name)).map(({ name, options }) => {
    const share = shareIn(options);
    return { name, driver: 'local', mountpoint: `/var/lib/docker/volumes/${name}/_data`, created_at: new Date().toISOString(), stack: stack.name, system: false, ...(share ? { share } : {}) };
  });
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
