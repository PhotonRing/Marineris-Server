// A mount kept in memory: its size is a number and a unit in the form, and bytes
// for the API (internal/stacks/memory.go).

export const MEMORY_UNITS = { MB: 2 ** 20, GB: 2 ** 30 };

// What the form shows of a size; nothing when the file gives none.
export function sizeFields(bytes) {
  if (!bytes) return { amount: '', unit: 'MB' };
  const unit = bytes % MEMORY_UNITS.GB === 0 ? 'GB' : 'MB';
  return { amount: String(bytes / MEMORY_UNITS[unit]), unit };
}

export const newMemory = () => ({ source: '', external: false, newVolume: false, read_only: false, mode: '', no_size: false, amount: '64', unit: 'MB' });

const bytesOf = (m) => (m.amount.trim() ? Number(m.amount) * MEMORY_UNITS[m.unit] : 0);

// The fields the API receives of a row. One that cannot be edited goes back as it came.
export function memoryToSend(m) {
  if (m.type !== 'tmpfs') return {};
  return { size: m.editable ? bytesOf(m) : (m.size ?? 0), mode: (m.mode ?? '').trim() };
}

// The first size that is not a whole number, as mountError gives it; null when there
// is none. An empty one is for the server, which knows if the mount had none before.
export function memoryProblem(rows) {
  const row = rows.findIndex((m) => m.type === 'tmpfs' && m.editable && m.amount.trim() && !(/^\d+$/.test(m.amount.trim()) && bytesOf(m) > 0 && Number.isSafeInteger(bytesOf(m))));
  return row < 0 ? null : { row, field: 'size', text: 'the size must be a whole number of MB or GB, above zero' };
}
