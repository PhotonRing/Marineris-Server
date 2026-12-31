// The volumes that Docker has otherwise than the file says, as the API lists them
// (volumeChange in internal/api/stack_volume_changes.go).

// What is said next to such a volume. What Docker has decides: a Network share can be
// made again, an ordinary volume holds its data.
export function describeVolumeChange({ is, wants }) {
  if (is) return 'This change is waiting to be applied: Docker keeps the Network share as it was until you apply the changes or recreate the service.';
  const why = 'This change is not applied: Docker cannot change a volume without deleting its data.';
  return wants ? `${why} To use the Network share, declare it under another volume name.` : why;
}

// What is said once the question about a changed share was cancelled.
export const shareKept = 'Nothing was stopped. The change of the Network share stays saved: apply it when you want.';

// The mark of the stack, '' without a change.
export function volumeChangesMark(changes) {
  if (!changes.length) return '';
  const names = changes.map((c) => c.name).join(', ');
  return changes.length === 1 ? `volume ${names}: change not applied` : `volumes ${names}: changes not applied`;
}
