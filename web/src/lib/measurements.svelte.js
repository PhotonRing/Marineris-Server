// The period of every graph, and the measurements over it.
import { get, describe } from './api.js';
import { knownPeriod, refreshSeconds } from './periods.js';
import { whileVisible } from './whilevisible.js';

const KEY = 'marineris-period';

function remembered() {
  try {
    return knownPeriod(localStorage.getItem(KEY));
  } catch {
    return knownPeriod(null); // private mode
  }
}

// One choice for all the pages; choosePeriod changes it.
export const period = $state({ value: remembered() });

export function choosePeriod(value) {
  period.value = knownPeriod(value);
  try {
    localStorage.setItem(KEY, period.value);
  } catch {
    /* private mode */
  }
}

// measurementsOf follows what the API answers at a path over the period chosen,
// for as long as the component that calls it is there. path is a function: when
// its result changes, what was read before is forgotten. always is a period that
// takes the place of the one chosen, for what only shows the current values.
//   data    the answer, null until the first one
//   period  the one data is over: the one chosen before, until the new answer
//   error   why the last reading failed; data is then the one before
export function measurementsOf(path, always = '') {
  let answer = $state.raw(null);
  let error = $state('');
  $effect(() => {
    const from = path();
    const over = always || period.value;
    let gone = false;
    let reading = false;
    error = '';
    const stop = whileVisible(async () => {
      if (reading) return;
      reading = true;
      try {
        const data = await get(`${from}?period=${over}`);
        if (gone) return;
        answer = { from, over, data };
        error = '';
      } catch (err) {
        if (!gone) error = describe(err);
      } finally {
        reading = false;
      }
    }, refreshSeconds(over));
    return () => {
      gone = true;
      stop();
    };
  });
  const current = $derived(answer?.from === path() ? answer : null);
  return {
    get data() {
      return current?.data ?? null;
    },
    get period() {
      return current?.over ?? (always || period.value);
    },
    get error() {
      return error;
    },
  };
}
