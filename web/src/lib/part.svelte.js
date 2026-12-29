// A part of a page that loads by itself: nothing it waits for holds the others.
import { untrack } from 'svelte';
import { get, describe } from './api.js';
import { whileVisible } from './whilevisible.js';

// partOf reads a path of the API at once, again at each load(), and by itself every
// so many seconds when every is given (then only in a component):
//   data     the answer, null until it has come and after a failure: an old
//            one could be wrong
//   error    why the last reading failed
//   loading  a reading is under way
export function partOf(path, every = 0) {
  let data = $state.raw(null);
  let error = $state('');
  let loading = $state(false);
  let asked = 0;

  async function load() {
    const mine = ++asked;
    loading = true;
    try {
      const answer = await get(path);
      if (mine !== asked) return; // asked again meanwhile
      data = answer;
      error = '';
    } catch (err) {
      if (mine !== asked) return;
      data = null;
      error = describe(err);
    }
    loading = false;
  }
  if (every) $effect(() => untrack(() => whileVisible(load, every)));
  else load();

  return {
    get data() {
      return data;
    },
    get error() {
      return error;
    },
    get loading() {
      return loading;
    },
    load,
  };
}
