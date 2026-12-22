import { afterRenderEffect, booleanAttribute, Component, computed, ElementRef, inject, input } from '@angular/core';
import { Router, RouterLink } from '@angular/router';
import { listVariants } from '@spartan-ng/helm/tabs';
import { Select } from './select';

// Route tabs: router links that open in a new tab, styled as the Spartan line tabs list and triggers.
export type RouteTab = { label: string; url: string; active: boolean };
@Component({
  selector: 'fp-route-tabs',
  imports: [RouterLink, Select],
  host: { class: '-mt-2 block' },
  template: `
    @if (compact()) {
      <fp-select
        class="md:hidden"
        hideLabel
        [label]="label()"
        [options]="options()"
        [value]="current()"
        (valueChange)="open($event)"
      />
    }
    <nav
      data-variant="line"
      data-orientation="horizontal"
      class="group/tabs overflow-x-auto border-b"
      [class.max-md:hidden]="compact()"
      [attr.aria-label]="label()"
    >
      <div data-variant="line" [class]="list">
        @for (tab of tabs(); track tab.url) {
          <a
            [class]="trigger"
            [routerLink]="tab.url"
            [attr.data-active]="tab.active ? '' : null"
            [attr.aria-current]="tab.active ? 'page' : null"
            >{{ tab.label }}</a
          >
        }
      </div>
    </nav>
  `,
})
export class RouteTabs {
  readonly label = input.required<string>();
  readonly tabs = input.required<RouteTab[]>();
  // For more tabs than a phone has room for: a select takes their place there.
  readonly compact = input(false, { transform: booleanAttribute });
  readonly options = computed(() => this.tabs().map((tab) => ({ value: tab.url, label: tab.label })));
  readonly current = computed(() => this.tabs().find((tab) => tab.active)?.url ?? '');
  private readonly router = inject(Router);
  readonly list = listVariants({ variant: 'line' }) + ' h-9 justify-start';
  readonly trigger =
    "gap-1.5 rounded-none border border-transparent px-2 py-0.5 text-xs font-medium [&_ng-icon:not([class*='text-'])]:text-[length:--spacing(4)] focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:outline-ring text-foreground/60 hover:text-foreground dark:text-muted-foreground dark:hover:text-foreground relative inline-flex h-[calc(100%-1px)] flex-none items-center justify-center whitespace-nowrap transition-all focus-visible:ring-[3px] focus-visible:outline-1 data-active:text-foreground after:bg-foreground after:absolute after:inset-x-0 after:bottom-[-5px] after:h-0.5 after:opacity-0 after:transition-opacity data-active:after:opacity-100";
  open(url: string) {
    if (url && url !== this.current()) void this.router.navigateByUrl(url);
  }
  constructor() {
    const host = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;
    // On narrow screens the current tab may start outside the visible part.
    afterRenderEffect(() => {
      this.tabs();
      const list = host.querySelector('nav');
      const active = host.querySelector<HTMLElement>('[aria-current=page]');
      if (list && active) list.scrollLeft = active.offsetLeft - (list.clientWidth - active.offsetWidth) / 2;
    });
  }
}
