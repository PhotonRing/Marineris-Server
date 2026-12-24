// A part of a page that loads by itself: nothing it waits for holds the others.
import { get, describe } from './api.js';

// partOf reads a path of the API at once, and again at each load():
//   data     the answer, null until it has come and after a failure: an old
//            one could be wrong
//   error    why the last reading failed
//   loading  a reading is under way
export function partOf(path) {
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
  load();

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
