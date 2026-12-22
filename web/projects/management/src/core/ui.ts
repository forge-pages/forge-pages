import { afterRenderEffect, Component, Directive, ElementRef, inject, input, output } from '@angular/core';
import { RouterLink } from '@angular/router';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideBuilding2,
  lucideCircleCheck,
  lucideFingerprint,
  lucideFolderGit2,
  lucideGitPullRequest,
  lucideGlobe,
  lucideInfo,
  lucideKeyRound,
  lucideMailPlus,
  lucideMapPinOff,
  lucideMonitorSmartphone,
  lucideRocket,
  lucideSearchX,
  lucideShieldCheck,
  lucideTriangleAlert,
  lucideUsers,
} from '@ng-icons/lucide';
import { HlmAlertImports } from '@spartan-ng/helm/alert';
import { HlmBadge } from '@spartan-ng/helm/badge';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmEmptyImports } from '@spartan-ng/helm/empty';
import { HlmSpinner } from '@spartan-ng/helm/spinner';
import { listVariants } from '@spartan-ng/helm/tabs';

// Components here take a `title` input; '[attr.title]': 'null' keeps it from also becoming a tooltip.

// Empty state (SimUI empty-state-01): an icon tile, a short title, one line of explanation, then the primary
// action with secondary links beneath (projected with the `actions` and `links` attributes).
@Component({
  selector: 'fp-empty',
  imports: [NgIcon, HlmEmptyImports],
  providers: [
    provideIcons({
      lucideBuilding2,
      lucideFingerprint,
      lucideFolderGit2,
      lucideGitPullRequest,
      lucideGlobe,
      lucideKeyRound,
      lucideMailPlus,
      lucideMapPinOff,
      lucideMonitorSmartphone,
      lucideRocket,
      lucideSearchX,
      lucideShieldCheck,
      lucideUsers,
    }),
  ],
  host: { class: 'block', '[attr.title]': 'null' },
  template: `
    <hlm-empty class="gap-5 px-4 py-8 sm:px-6">
      <hlm-empty-header class="gap-3">
        <hlm-empty-media variant="icon" class="border" aria-hidden="true">
          <ng-icon [name]="icon()" aria-hidden="true" />
        </hlm-empty-media>
        <p hlmEmptyTitle>{{ title() }}</p>
        <p hlmEmptyDescription class="max-w-md text-pretty"><ng-content /></p>
      </hlm-empty-header>
      <hlm-empty-content class="empty:hidden"><ng-content select="[actions]" /></hlm-empty-content>
      <div class="flex flex-wrap justify-center gap-x-4 text-xs empty:hidden [&_a]:inline-block [&_a]:py-1">
        <ng-content select="[links]" />
      </div>
    </hlm-empty>
  `,
})
export class Empty {
  readonly icon = input.required<string>();
  readonly title = input.required<string>();
}

// Page header (SimUI page header): the title and an optional description on the left, actions on the right.
@Component({
  selector: 'fp-page-header',
  host: { class: 'flex flex-wrap items-end justify-between gap-x-4 gap-y-3', '[attr.title]': 'null' },
  template: `
    <div class="grid min-w-0 gap-1">
      <h1 class="text-xl font-semibold tracking-tight text-balance">{{ title() }}</h1>
      <div class="text-muted-foreground text-xs empty:hidden"><ng-content select="[description]" /></div>
    </div>
    <div class="flex flex-wrap items-center gap-2 empty:hidden"><ng-content select="[actions]" /></div>
  `,
})
export class PageHeader {
  readonly title = input.required<string>();
}

// A detail list: labels in a muted column beside their values, stacked on narrow screens.
@Directive({
  selector: 'dl[fpFacts]',
  host: {
    class:
      'grid grid-cols-1 gap-x-6 text-xs sm:grid-cols-[max-content_minmax(0,1fr)] sm:items-baseline sm:gap-y-2.5 [&_dd]:min-w-0 [&_dd+dt]:mt-2.5 sm:[&_dd+dt]:mt-0 [&_dt]:text-muted-foreground',
  },
})
export class Facts {}

// Semantic color only where the value needs attention; everything else is a neutral badge.
const bad = new Set(['failed', 'error', 'expired', 'revoked', 'login expired', 'not_owner', 'orphaned']);
const warn = new Set(['pending', 'unverified', 'awaiting verification', 'renewal error']);
// Past or unused states step back.
const quiet = new Set(['inactive', 'redeemed', 'not_requested']);
export function tone(value: string | undefined | null) {
  const v = (value ?? '').toLowerCase();
  return bad.has(v) ? 'bad' : warn.has(v) ? 'warn' : quiet.has(v) ? 'quiet' : 'neutral';
}

// A status badge whose variant follows tone(); `label` overrides the text shown for the value.
@Component({
  selector: 'fp-status',
  imports: [HlmBadge],
  host: { class: 'inline-flex' },
  template: `
    @switch (tone(value())) {
      @case ('bad') {
        <span hlmBadge variant="destructive">{{ label() ?? value() }}</span>
      }
      @case ('warn') {
        <span hlmBadge variant="outline" class="border-warning/40 bg-warning/10 text-warning">{{
          label() ?? value()
        }}</span>
      }
      @case ('quiet') {
        <span hlmBadge variant="outline" class="text-muted-foreground">{{ label() ?? value() }}</span>
      }
      @default {
        <span hlmBadge variant="secondary">{{ label() ?? value() }}</span>
      }
    }
  `,
})
export class Status {
  readonly value = input<string | null | undefined>('');
  readonly label = input<string>();
  readonly tone = tone;
}

// A Spartan alert with the matching lucide icon. Errors are announced (role=alert); warnings and notes are not.
@Component({
  selector: 'fp-alert',
  imports: [NgIcon, HlmAlertImports],
  providers: [provideIcons({ lucideTriangleAlert, lucideInfo, lucideCircleCheck })],
  host: { class: 'block', '[attr.title]': 'null' },
  template: `
    <div
      hlmAlert
      [variant]="tone() === 'error' ? 'destructive' : 'default'"
      [attr.role]="tone() === 'error' ? 'alert' : null"
    >
      <ng-icon
        size="16"
        aria-hidden="true"
        [name]="tone() === 'info' ? 'lucideInfo' : tone() === 'success' ? 'lucideCircleCheck' : 'lucideTriangleAlert'"
        [class.text-warning]="tone() === 'warning'"
        [class.text-muted-foreground]="tone() === 'info'"
      />
      @if (title()) {
        <p hlmAlertTitle>{{ title() }}</p>
      }
      <div hlmAlertDescription class="text-pretty"><ng-content /></div>
    </div>
  `,
})
export class Alert {
  readonly tone = input<'warning' | 'error' | 'info' | 'success'>('warning');
  readonly title = input<string>();
}

// Loading state: a Spartan spinner announced as a status with a visible label.
@Component({
  selector: 'fp-loading',
  imports: [HlmSpinner],
  host: { class: 'text-muted-foreground flex items-center justify-center gap-2 py-8 text-xs' },
  template: `<hlm-spinner [aria-label]="label()" /><span aria-hidden="true">{{ label() }}</span>`,
})
export class Loading {
  readonly label = input('Loading…');
}

// Route tabs: router links that open in a new tab, styled as the Spartan line tabs list and triggers.
export type RouteTab = { label: string; url: string; active: boolean };
@Component({
  selector: 'fp-route-tabs',
  imports: [RouterLink],
  host: { class: 'group/tabs -mt-2 block overflow-x-auto border-b', 'data-orientation': 'horizontal' },
  template: `
    <nav data-variant="line" [attr.aria-label]="label()" [class]="list">
      @for (tab of tabs(); track tab.url) {
        <a
          [class]="trigger"
          [routerLink]="tab.url"
          [attr.data-active]="tab.active ? '' : null"
          [attr.aria-current]="tab.active ? 'page' : null"
          >{{ tab.label }}</a
        >
      }
    </nav>
  `,
})
export class RouteTabs {
  readonly label = input.required<string>();
  readonly tabs = input.required<RouteTab[]>();
  readonly list = listVariants({ variant: 'line' }) + ' h-9 justify-start';
  readonly trigger =
    "gap-1.5 rounded-none border border-transparent px-2 py-0.5 text-xs font-medium [&_ng-icon:not([class*='text-'])]:text-[length:--spacing(4)] focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:outline-ring text-foreground/60 hover:text-foreground dark:text-muted-foreground dark:hover:text-foreground relative inline-flex h-[calc(100%-1px)] flex-none items-center justify-center whitespace-nowrap transition-all focus-visible:ring-[3px] focus-visible:outline-1 data-active:text-foreground after:bg-foreground after:absolute after:inset-x-0 after:bottom-[-5px] after:h-0.5 after:opacity-0 after:transition-opacity data-active:after:opacity-100";
  constructor() {
    const host = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;
    // On narrow screens the current tab may start outside the visible part.
    afterRenderEffect(() => {
      this.tabs();
      const active = host.querySelector<HTMLElement>('[aria-current=page]');
      if (active) host.scrollLeft = active.offsetLeft - (host.clientWidth - active.offsetWidth) / 2;
    });
  }
}

// A dialog with a form, open for as long as it is rendered: create it when it opens, so it starts fresh, and
// remove it on `closed`. Buttons go in the `actions` slot next to Cancel.
@Component({
  selector: 'fp-dialog',
  imports: [HlmDialogImports, HlmButton],
  host: { '[attr.title]': 'null' },
  template: `
    <hlm-dialog state="open" (stateChanged)="$event === 'closed' && closed.emit()">
      <hlm-dialog-content *hlmDialogPortal="let ctx" class="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-lg">
        <hlm-dialog-header>
          <h2 hlmDialogTitle>{{ title() }}</h2>
          <p hlmDialogDescription>{{ description() }}</p>
        </hlm-dialog-header>
        <fieldset class="grid min-w-0 gap-4" [disabled]="pending()">
          <ng-content />
          <hlm-dialog-footer>
            <button hlmBtn variant="outline" hlmDialogClose>Cancel</button>
            <ng-content select="[actions]" />
          </hlm-dialog-footer>
        </fieldset>
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class FormDialog {
  readonly title = input.required<string>();
  readonly description = input.required<string>();
  readonly pending = input(false);
  readonly closed = output();
}

// Avatar fallback: the first letters of up to two words of a name.
export function initials(name: string | undefined | null) {
  const words = (name ?? '')
    .trim()
    .split(/[\s._-]+/)
    .filter(Boolean);
  return (words.length > 1 ? words[0][0] + words[1][0] : (words[0] ?? '?').slice(0, 2)).toUpperCase();
}

// Short commit identifiers keep tables compact; the full value stays in a title attribute.
export function short(sha: string | undefined | null) {
  return (sha ?? '').slice(0, 7);
}

const units = ['B', 'kB', 'MB', 'GB'];
export function size(bytes: number | undefined | null) {
  let value = bytes ?? 0,
    unit = 0;
  while (value >= 1000 && unit < units.length - 1) {
    value /= 1000;
    unit++;
  }
  return new Intl.NumberFormat(undefined, { maximumFractionDigits: unit ? 1 : 0 }).format(value) + ' ' + units[unit];
}
