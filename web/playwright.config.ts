import { defineConfig } from '@playwright/test';

// Browser checks target the local pilot and use the installed Chrome browser.
export default defineConfig({
  testDir: './tests',
  workers: 1,
  use: {
    channel: 'chrome',
    baseURL:
      'http://127.0.0.1:' + (process.env.GRIDHELM_PORTAL_TEST_PORT ?? '18083'),
  },
});
