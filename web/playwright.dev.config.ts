import { defineConfig } from '@playwright/test';
import { resolve } from 'node:path';

// Exercise the same ports and callback as make run + make web-dev, in a
// separate data directory. Never attach these tests to a running instance.
export default defineConfig({
  testDir: 'dev-e2e',
  outputDir: 'test-results/dev-runs',
  use: { baseURL: 'http://localhost:4200', trace: 'off', screenshot: 'off', video: 'off' },
  webServer: [
    { command: 'go run ../dev/fakeforge/cmd/fakeforge -addr 127.0.0.1:9000', port: 9000, stderr: 'ignore' },
    {
      command: 'go run -tags devseed ../server/cmd/forge-pages-server --config ../dev/server.yml',
      url: 'http://localhost:8080/healthz',
      stderr: 'ignore',
      env: {
        FORGE_PAGES_LISTEN: '127.0.0.1:8080',
        FORGE_PAGES_DATA_DIR: resolve('test-results/dev-data'),
        FORGE_PAGES_WEB_ENABLED: 'true',
        FAKEFORGE_URL: 'http://localhost:9000',
      },
    },
    { command: 'pnpm start', url: 'http://localhost:4200' },
  ],
});
