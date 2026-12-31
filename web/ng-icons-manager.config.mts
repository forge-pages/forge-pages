import { defineConfig } from 'ng-icons-manager';

// Copies the icons each application names to its icons/ folder, which libs/icons/loader.ts reads. Names that are not
// written in an <ng-icon name="…"> need an i(…) comment; check-icons.mjs reports the ones without. Spartan
// components (libs/ui) register their own icons.
export default defineConfig({
  defaults: { exclude: ['**/*.spec.ts'] },
  jobs: {
    viewer: { inputDirs: ['projects/viewer/src'], outputDir: 'projects/viewer/public/icons' },
    management: { inputDirs: ['projects/management/src'], outputDir: 'projects/management/public/icons' },
  },
});
