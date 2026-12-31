// The mounts of a service, as the API gives them (internal/stacks/mounts.go).

import { memoryToSend, sizeFields } from './memory.js';

export const MOUNT_TYPES = { volume: 'Volume', bind: 'Host folder', tmpfs: 'Memory', other: 'Other' };

// The rows of the form. newVolume: the name of a new volume is being typed.
export const mountRows = (mounts) => mounts.map((m) => ({ ...m, external: false, newVolume: false, ...(m.type === 'tmpfs' && { mode: m.mode ?? '', ...sizeFields(m.size) }) }));

export const newMount = (declared) => ({ type: 'volume', source: declared[0] || '', target: '', read_only: false, later_disks: false, sub_folder: '', external: false, editable: true, newVolume: !declared.length });

// What the API receives of a row: the id says which entry of the file it is, and
// the server leaves alone one whose other fields did not change.
export const mountToSend = ({ id, type, source, target, read_only, later_disks, sub_folder, external, ...more }) => ({ ...(id && { id }), type, source, target, read_only, later_disks: !!later_disks, sub_folder: sub_folder ?? '', external: !!external, ...memoryToSend({ type, ...more }) });

// Which row, and which of its fields, an error of the API is about; null when it is
// about something else.
export function mountError(err) {
  const [, row, field = ''] = /^mounts\.(\d+)(?:\.(\w+))?$/.exec(err?.details?.field ?? '') ?? [];
  return row === undefined ? null : { row: Number(row), field, text: err.message.replace(/^mounts: /, '') };
}
