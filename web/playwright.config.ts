import { defineConfig } from '@playwright/test';
export default defineConfig({
  testDir: 'e2e',
  timeout: 60000,
  workers: 1,
  globalSetup: './e2e/setup.ts',
  use: { trace: 'off', screenshot: 'off', video: 'off' },
  outputDir: 'test-results/runs',
});
