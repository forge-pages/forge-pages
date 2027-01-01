import { test as base, expect, chromium } from '@playwright/test';
import { spawn } from 'node:child_process';
import { createInterface } from 'node:readline';
import { once } from 'node:events';
type Server = { url: string; site: string; preview: string; command: (name: string) => Promise<void> };
export const test = base.extend<{ mode: string; server: Server }>({
  mode: ['enabled', { option: true }],
  server: async ({ mode }, use) => {
    const child = spawn('test-results/server.test', ['-test.run=^TestPlaywright$', '-test.timeout=2m'], {
      env: { ...process.env, FP_PLAYWRIGHT: mode },
      stdio: ['pipe', 'pipe', 'inherit'],
    });
    const done = once(child, 'exit');
    const lines = createInterface({ input: child.stdout })[Symbol.asyncIterator]();
    async function read(prefix: string) {
      const { done, value } = await lines.next();
      if (done || !value.startsWith(prefix)) throw Error('Fixture failure: ' + value);
      return value.split(' ');
    }
    try {
      const [, url, site, preview] = await read('READY');
      await use({
        url,
        site,
        preview,
        command: async (name) => {
          child.stdin.write(name + '\n');
          await read('OK');
        },
      });
    } finally {
      child.stdin.end();
      expect((await done)[0]).toBe(0);
    }
  },
  page: async ({ server }, use) => {
    const browser = await chromium.launch({
      args: ['--no-proxy-server', '--host-resolver-rules=MAP docs.example.org 127.0.0.1:' + new URL(server.url).port],
    });
    try {
      const context = await browser.newContext({ reducedMotion: 'reduce', timezoneId: 'UTC' });
      const page = await context.newPage();
      page.setDefaultTimeout(7500);
      const issues: string[] = [];
      await context.addInitScript(() => {
        document.addEventListener('securitypolicyviolation', (event) => {
          console.error('CSP violation in ' + event.effectiveDirective);
        });
      });
      page.on('pageerror', (error) =>
        issues.push(new URL(page.url()).pathname + ' ' + error.name + ' ' + error.message.slice(0, 10)),
      );
      page.on('console', (message) => {
        if (
          ['warning', 'error'].includes(message.type()) &&
          !/^Failed to load resource: the server responded with a status of (4\d\d|503)/.test(message.text())
        )
          issues.push(message.text().split('?')[0]);
      });
      await use(page);
      expect(issues).toEqual([]);
    } finally {
      await browser.close();
    }
  },
});
export { expect };
