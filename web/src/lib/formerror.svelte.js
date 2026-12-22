import { describe } from './api.js';

// The error of a form: the API names the field it is about, if any, and the
// form shows it there.
export function formError() {
  let text = $state('');
  let field = $state('');
  return {
    // What concerns no field.
    get general() {
      return field ? '' : text;
    },
    of: (name) => (field === name ? text : ''),
    clear() {
      text = field = '';
    },
    set(err) {
      text = describe(err);
      field = err.details?.field ?? '';
      // The field is known: say what is wrong next to it, without its API name.
      if (field) text = text.replace(`${field}: `, '');
    },
  };
}
