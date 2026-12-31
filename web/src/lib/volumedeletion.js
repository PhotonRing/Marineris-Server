// What a deletion says of volumes, as the API lists them (volumeView in
// internal/api/volume_shares.go): the files of a Network share stay.

const named = (share) => `${share.kind} share${share.address ? ` ${share.address}` : ''}`;

// What follows the name of the volume in "Deleting films ...".
export function deletedVolume(share) {
  if (!share) return 'permanently destroys its data.';
  return `only removes the volume from this server: the files of the ${named(share)} stay on the other machine.`;
}

// What the box to delete a stack with its volumes says. volumes: those that would
// go, null while they are not known: the worst is then said.
export function deletedWithStack(volumes) {
  const shares = volumes?.filter((v) => v.share) ?? [];
  const lost = !volumes || volumes.length > shares.length;
  const list = shares.map((v) => `${v.name}, ${named(v.share)}`).join('; ');
  return {
    label: `Also delete its volumes${lost ? ' (data loss)' : ''}`,
    note: shares.length ? `${lost ? 'Except' : 'Only'} Network shares, whose files stay on the other machine: ${list}.` : '',
  };
}
