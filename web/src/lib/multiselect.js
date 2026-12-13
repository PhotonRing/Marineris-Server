// The logic of the searchable multi-select (components/MultiSelect.svelte),
// kept apart from Svelte so node --test covers it.

// Lower case, without accents: "Léa" matches "lea".
function fold(s) {
  return String(s ?? '').normalize('NFD').replace(/[̀-ͯ]/g, '').toLowerCase();
}

// The options whose label or hint contains the query; all of them when it is empty.
export function filterOptions(options, query) {
  const q = fold(query).trim();
  if (!q) return options;
  return options.filter((o) => fold(o.label).includes(q) || fold(o.hint).includes(q));
}

// The chosen values with value added, or removed when it was chosen.
export function toggle(values, value) {
  return values.includes(value) ? values.filter((v) => v !== value) : [...values, value];
}

// Backspace in the empty search field: the last chosen value that is not locked goes.
export function removeLast(values, locked) {
  for (let i = values.length - 1; i >= 0; i--) {
    if (!locked.has(values[i])) return values.filter((_, j) => j !== i);
  }
  return values;
}

// The arrows: the next (delta 1) or previous (-1) option, wrapping around;
// -1 when there is none. From -1 (nothing active), down goes to the first.
export function moveActive(index, delta, count) {
  if (count === 0) return -1;
  if (index < 0) return delta > 0 ? 0 : count - 1;
  return (index + delta + count) % count;
}
