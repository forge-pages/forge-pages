import { ChangeDetectionStrategy, Component } from '@angular/core';

/** The forge-pages cube (docs/branding/logo.png) as SVG, so it adapts to dark mode and stays tiny. */
@Component({
  selector: 'fp-logo',
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'inline-block' },
  template: `
    <svg viewBox="300 160 700 920" class="size-full" aria-hidden="true" focusable="false">
      <polygon points="668,182 908,327 565,532 323,393" fill="var(--brand-accent)" />
      <polygon points="975,380 975,805 778,922 778,625 684,572 684,553" fill="var(--brand-accent)" />
      <polygon points="323,393 750,638 750,1055 323,805" fill="var(--brand-face)" />
    </svg>
  `,
})
export class Logo {}
