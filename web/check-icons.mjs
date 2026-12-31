// ng-icons-manager only finds names in <ng-icon name="…"> and i(…) comments and skips all others silently.
// Fail when the sources name an icon it did not copy.
import { existsSync } from 'node:fs';
import { readdir, readFile } from 'node:fs/promises';
import { join } from 'node:path';
import config from './ng-icons-manager.config.mts';

const missing = [];
for (const { inputDirs, outputDir } of Object.values(config.jobs))
  for (const dir of inputDirs)
    for (const file of await readdir(join(import.meta.dirname, dir), { recursive: true })) {
      if (!/\.(ts|html)$/.test(file) || file.endsWith('.spec.ts')) continue;
      const source = await readFile(join(import.meta.dirname, dir, file), 'utf8');
      for (const icon of new Set(source.match(/\blucide[A-Z]\w*/g)))
        if (!existsSync(join(import.meta.dirname, outputDir, icon + '.svg')))
          missing.push(`${join(dir, file)}: ${icon}`);
    }
if (missing.length)
  throw Error('Icons without a file. Name them in an i(…) comment next to their use:\n' + missing.join('\n'));
