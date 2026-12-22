import { ChangeDetectionStrategy, Component } from '@angular/core';

import { Logo } from '@shared/branding/logo';

/**
 * The frame of every viewer page: forge-pages branding only. Deployed sites never style this page, and it
 * names no repository or owner.
 */
@Component({
  selector: 'fp-page',
  imports: [Logo],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'flex min-h-dvh flex-col items-center bg-muted/40 px-4 py-10 sm:justify-center' },
  template: `
    <header class="mb-6 flex items-center gap-2">
      <fp-logo class="size-8" />
      <span class="text-lg font-semibold tracking-tight">forge-pages</span>
    </header>
    <main class="w-full max-w-sm">
      <ng-content />
    </main>
    <footer class="text-muted-foreground mt-8 text-center text-xs">
      Access to this site is checked by forge-pages.
    </footer>
  `,
})
export class Page {}
