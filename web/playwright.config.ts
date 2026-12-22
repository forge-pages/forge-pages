import { defineConfig } from '@playwright/test';
export default defineConfig({
  testDir: 'e2e',
  snapshotPathTemplate: '{testDir}/baselines/{platform}/{arg}{ext}',
  expect: {
    toHaveScreenshot: { animations: 'disabled', caret: 'hide', maxDiffPixelRatio: 0.001 },
  },
  timeout: 60000,
  forbidOnly: !!process.env['CI'],
  workers: 1,
  globalSetup: './e2e/setup.ts',
  use: { trace: 'off', screenshot: 'off', video: 'off' },
  outputDir: 'test-results/runs',
});
