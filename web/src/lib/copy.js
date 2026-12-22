import { toast } from './state.svelte.js';

// Copies a value and says so; name is what it is called on the page.
export async function copy(value, name) {
  try {
    await navigator.clipboard.writeText(value);
    toast(`${name} copied`);
  } catch {
    toast('Copy failed: select the text and copy it', 'error');
  }
}
