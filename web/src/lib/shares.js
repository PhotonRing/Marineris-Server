// The Network shares of a stack, as the API gives them
// (internal/stacks/share_fields.go), and their form.

export const SHARE_KINDS = { NFS: 'NFS share', SMB: 'SMB share' };

const SMB_FIELDS = { user: '', password: '', uid: '', gid: '' };

// user: the "user" of the service, whose numbers the files of an SMB share get.
export function newShare(kind, user = '') {
  const [, uid = '', gid = ''] = /^(\d+)(?::(\d+))?$/.exec(user) ?? [];
  return { kind, server: '', folder: '', version: kind === 'NFS' ? '4' : '', ...SMB_FIELDS, uid, gid, read_only: false, options: '' };
}

export const shareAddress = (s) => (s.kind === 'SMB' ? `//${s.server}/${s.folder}` : `${s.server}:${s.folder}`);

// The versions to choose from: also the one of the file, when it says another.
export function nfsVersions(current) {
  const known = [['4', '4'], ['3', '3 (older servers)']];
  if (known.some(([v]) => v === current)) return known;
  return [...known, [current, current || '3, as the file gives none']];
}

export const shareRows = (shares) => shares.map((s) => ({ ...SMB_FIELDS, ...s, used_by: [...s.used_by] }));

// What the API receives. Without a password, the one there is stays.
const fields = ({ name, kind, server, folder, version, user = '', password, uid = '', gid = '', read_only, options }) => ({
  name, kind, server, folder, version, user, ...(password && { password }), uid, gid, read_only, options,
});

// The shares to save with a service: the new ones of its mounts (m.share), and those
// of the stack that the form changed. row: the mount that shows it, or -1.
export function sharesToSend(mounts, shares, before) {
  const same = (a, b) => JSON.stringify(fields(a)) === JSON.stringify(fields(b));
  return [
    ...mounts.flatMap((m, row) => (m.type === 'volume' && m.newVolume && m.share ? [{ row, share: { ...fields({ ...m.share, name: m.source }), new: true } }] : [])),
    ...shares.filter((s) => s.editable && !before.some((b) => b.name === s.name && same(b, s)))
      .map((s) => ({ row: mounts.findIndex((m) => m.type === 'volume' && m.source === s.name), share: fields(s) })),
  ];
}

// Which mount, and which of its fields, an error of the API about a share is for;
// null when no mount shows it. sent: what sharesToSend gave.
export function shareError(err, sent) {
  const [, i, field] = /^shares\.(\d+)\.(\w+)$/.exec(err?.details?.field ?? '') ?? [];
  const about = sent[i];
  if (!about || about.row < 0) return null;
  return { row: about.row, field: field === 'name' ? 'source' : `share-${field}`, text: err.message.replace(/^shares: /, '') };
}

const words = new Intl.ListFormat('en');
// The services that get the password of a share with the whole .env; inFile: it is in
// compose.yaml, and only a new one goes to .env.
export function alsoReceive(services, inFile) {
  const several = services.length > 1;
  const receive = inFile ? 'would then also receive it' : `also ${several ? 'receive' : 'receives'} this password`;
  return `${words.format(services)} ${receive}, because ${several ? 'they read' : 'it reads'}`;
}

// The other services that mount a share.
export const otherUsers = (share, service) => share.used_by.filter((s) => s !== service);
