// ng-icons-manager only finds names in <ng-icon name="…"> and i(…) comments and skips all others silently.
// Fail when the sources name an icon it did not copy. Then combine the files of each application into the
// all.json that libs/icons/loader.ts reads.
import { readdir, readFile, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import config from './ng-icons-manager.config.mts';

const missing = [];
for (const { inputDirs, outputDir } of Object.values(config.jobs)) {
  const output = join(import.meta.dirname, outputDir);
  const icons = {};
  for (const file of (await readdir(output)).sort())
    if (file.endsWith('.svg')) icons[file.slice(0, -4)] = (await readFile(join(output, file), 'utf8')).trim();
  for (const dir of inputDirs)
    for (const file of await readdir(join(import.meta.dirname, dir), { recursive: true })) {
      if (!/\.(ts|html)$/.test(file) || file.endsWith('.spec.ts')) continue;
      const source = await readFile(join(import.meta.dirname, dir, file), 'utf8');
      for (const icon of new Set(source.match(/\blucide[A-Z]\w*/g)))
        if (!icons[icon]) missing.push(`${join(dir, file)}: ${icon}`);
    }
  await writeFile(join(output, 'all.json'), JSON.stringify(icons));
}
if (missing.length)
  throw Error('Icons without a file. Name them in an i(…) comment next to their use:\n' + missing.join('\n'));
