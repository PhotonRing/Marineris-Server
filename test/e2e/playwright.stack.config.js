// End-to-end tests against the whole stack (Caddy, Authelia, Valkey,
// CrowdSec) started by deploy/demo/demo.sh up: the UI's local listener on
// localhost:8081, the rest under *.marineris.localhost (Chromium resolves
// *.localhost to this computer). Start the demo first; the suite does the
// first-run setup itself, so it needs a fresh demo (demo.sh down, then up).
import { defineConfig } from '@playwright/test';

export default defineConfig({
  testDir: './stack',
  globalSetup: './stack/setup.js',
  fullyParallel: false,
  workers: 1,
  // Once on a pull request, never in the weekly run nor here (ci.yml).
  retries: Number(process.env.RETRIES ?? 0),
  // Authelia restarts on every change to its configuration (routes, domains,
  // settings, Users): steps wait for it.
  timeout: 10 * 60_000,
  expect: { timeout: 30_000 },
  reporter: [['list'], ['html', { open: 'never' }], ...(process.env.CI ? [['github']] : [])],
  use: {
    baseURL: 'http://localhost:8081',
    // Certificates come from Caddy's local CA.
    ignoreHTTPSErrors: true,
    // Chromium drops what it is loading when a container restarts. Without
    // these limits, the next step waits for the whole timeout of the test.
    actionTimeout: 30_000,
    navigationTimeout: 60_000,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
});
