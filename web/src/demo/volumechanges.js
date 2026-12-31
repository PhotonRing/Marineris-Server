// The volumes of Docker in the static demo, compared with those the files declare:
// same answer as internal/stacks/volume_changes.go. A password is only compared in
// its place.
import { shareIn } from './volumes.js';

const localDriver = (driver) => !driver || driver === 'local';

function shareKind({ driver, options }) {
  const flags = String(options.o ?? '').split(',');
  if (!localDriver(driver) || flags.includes('bind') || flags.includes('rbind')) return '';
  return { nfs: 'NFS', nfs4: 'NFS', cifs: 'SMB' }[options.type] ?? '';
}

// What a mount option sets: "ro" and "rw" set the same.
const settingOf = (option) => {
  const name = option.split('=')[0];
  return { rw: 'ro', nfsvers: 'vers' }[name] ?? name.replace(/^no/, '');
};

// The order of the list "o" does not count, but between options of the same setting.
function inOrder(list) {
  if (/pass|\\/i.test(list)) return list;
  const compare = (a, b) => (a < b ? -1 : Number(a > b));
  return list.split(',').filter(Boolean).sort((a, b) => compare(settingOf(a), settingOf(b))).join(',');
}
const said = ({ driver, options }) => JSON.stringify([localDriver(driver) ? 'local' : driver, ...Object.keys(options).sort().map((k) => [k, k === 'o' ? inOrder(options[k]) : options[k]])]);

// A renamed stack keeps its volumes: the server writes their names in the file, the
// demo remembers what the file calls them.
export const volumeOf = (volumes, stack, declared) => volumes.find((v) => v.name === declared.name) ?? volumes.find((v) => v.stack === stack && v.key === declared.key);
const seen = (v) => ({ driver: v.driver, options: v.options ?? {} });

// declared: what volumesOf (policy.js) gives of the file of the stack.
export function volumeChanges(volumes, stack, declared) {
  return declared.filter((d) => !d.external).flatMap((d) => {
    const has = volumeOf(volumes, stack, d);
    return has && said(seen(has)) !== said(d) ? [{ name: d.key, is: shareKind(seen(has)), wants: shareKind(d) }] : [];
  });
}

// The shares that a deployment, or the recreation of a service, makes again, and the
// services of the file that use them: as internal/stacks/share_changes.go does. uses
// lists the volumes of each service, by its name in the file.
export function sharesToApply(changes, uses, service) {
  const changed = changes.filter((c) => c.is).map((c) => c.name);
  const users = (share) => Object.keys(uses).filter((s) => uses[s].includes(share));
  if (!service) return { shares: changed, services: Object.keys(uses).filter((s) => uses[s].some((v) => changed.includes(v))) };
  const services = new Set([service]);
  const shares = new Set();
  for (let size = -1; size !== shares.size;) {
    size = shares.size;
    for (const share of changed.filter((c) => users(c).some((s) => services.has(s)))) {
      shares.add(share);
      users(share).forEach((s) => services.add(s));
    }
  }
  return { shares: changed.filter((c) => shares.has(c)), services: shares.size ? [...services] : [] };
}

// Why a share of a stack cannot be made again, '' when it can. others are the other
// stacks: their name, the volumes they declare, and whether their file can be read.
export function shareHeld(volumes, stack, declared, shares, others) {
  for (const share of shares) {
    const has = volumeOf(volumes, stack, declared.find((d) => d.key === share));
    const user = others.find((o) => o.declared.some((d) => d.name === has.name));
    const unread = others.find((o) => o.unread);
    const why = user ? `the stack "${user.name}" uses it too` : unread ? `the file of the stack "${unread.name}" cannot be read, so it may use it` : '';
    if (why) return `the change of the Network share "${share}" cannot be applied, and nothing was stopped: ${why}`;
  }
  return '';
}

// Makes shares again, as the file has them, under the names that Docker knows.
export function recreateShares(volumes, stack, declared, shares, now) {
  return shares.map((share) => {
    const d = declared.find((x) => x.key === share);
    const has = volumeOf(volumes, stack, d);
    Object.assign(has, { driver: d.driver || 'local', options: d.options, created_at: now });
    return has.name;
  });
}

// The volumes that a deployment creates: the others stay as they are.
export function missingVolumes(volumes, stack, declared, now) {
  return declared.filter((d) => !d.external && !volumeOf(volumes, stack, d))
    .map(({ key, name, driver, options }) => ({ name, key, driver: driver || 'local', options, mountpoint: `/var/lib/docker/volumes/${name}/_data`, created_at: now, stack, system: false }));
}

export function renameVolumes(volumes, from, to) {
  for (const v of volumes.filter((x) => x.stack === from)) {
    if (v.name.startsWith(`${from}_`)) v.key ??= v.name.slice(from.length + 1);
    v.stack = to;
  }
}

// The volumes as the API lists them: a share by its type and address, never by its
// options.
export const listed = (volumes) => volumes.map(({ key: _, options, ...v }) => {
  const share = shareIn({ driver: v.driver, options });
  return share ? { ...v, share } : v;
});
