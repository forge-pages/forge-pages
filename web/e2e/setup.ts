import { execFileSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
export default function setup() {
  mkdirSync('test-results', { recursive: true });
  execFileSync('go', ['test', '-c', '-o', 'test-results/server.test', '../server/internal/server'], {
    stdio: 'inherit',
  });
}
