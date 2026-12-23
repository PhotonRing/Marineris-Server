// The upgrade from a published version (test/upgrade/run.sh, which starts that
// version first): the stack's own settings, with one test of its own.
import stack from './playwright.stack.config.js';

export default { ...stack, testDir: './upgrade', reporter: [['list']] };
