import {
  afterRenderEffect,
  booleanAttribute,
  Component,
  computed,
  Directive,
  ElementRef,
  inject,
  input,
  model,
} from '@angular/core';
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
import { HlmEmptyImports } from '@spartan-ng/helm/empty';
import { HlmLabel } from '@spartan-ng/helm/label';
import { HlmSelectImports } from '@spartan-ng/helm/select';
import { HlmSpinner } from '@spartan-ng/helm/spinner';
import { listVariants } from '@spartan-ng/helm/tabs';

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
  host: { class: 'block' },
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
  host: { class: 'flex flex-wrap items-end justify-between gap-x-4 gap-y-3' },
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
      'grid grid-cols-1 gap-x-6 text-xs sm:grid-cols-[max-content_minmax(0,1fr)] sm:gap-y-2.5 [&_dd]:min-w-0 [&_dd+dt]:mt-2.5 sm:[&_dd+dt]:mt-0 [&_dt]:text-muted-foreground',
  },
})
export class Facts {}

// Semantic color only where the value needs attention; everything else is a neutral badge.
const bad = new Set(['failed', 'error', 'expired', 'revoked', 'login expired', 'not_owner', 'orphaned']);
const warn = new Set(['pending', 'unverified', 'awaiting verification', 'renewal error']);
export function tone(value: string | undefined | null) {
  const v = (value ?? '').toLowerCase();
  return bad.has(v) ? 'bad' : warn.has(v) ? 'warn' : 'neutral';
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
  host: { class: 'block' },
  template: `
    <div hlmAlert [variant]="tone() === 'error' ? 'destructive' : 'default'" [attr.role]="role()">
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
  readonly role = input<string | null>(null);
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
export const tabList = listVariants({ variant: 'line' }) + ' h-9 justify-start';
export const tabTrigger =
  "gap-1.5 rounded-none border border-transparent px-2 py-0.5 text-xs font-medium [&_ng-icon:not([class*='text-'])]:text-[length:--spacing(4)] focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:outline-ring text-foreground/60 hover:text-foreground dark:text-muted-foreground dark:hover:text-foreground relative inline-flex h-[calc(100%-1px)] flex-none items-center justify-center whitespace-nowrap transition-all focus-visible:ring-[3px] focus-visible:outline-1 data-active:text-foreground after:bg-foreground after:absolute after:inset-x-0 after:bottom-[-5px] after:h-0.5 after:opacity-0 after:transition-opacity data-active:after:opacity-100";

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

export type Option = { value: string; label: string };
let selects = 0;

// A labelled Spartan select bound to a string. It is a Signal Forms value control, so [formField] binds it
// directly; otherwise use [value] and (valueChange). The option with value '' is the placeholder ("default").
// Field errors reach the trigger through `invalid` and `describedBy`, the same attributes Invalid sets.
@Component({
  selector: 'fp-select',
  imports: [HlmSelectImports, HlmLabel],
  host: { class: 'grid min-w-0 gap-2' },
  template: `
    <label hlmLabel [for]="id" [class.sr-only]="hideLabel()">{{ label() }}</label>
    <hlm-select
      [value]="value()"
      (valueChange)="value.set($event ?? '')"
      [itemToString]="toLabel"
      [disabled]="disabled()"
    >
      <hlm-select-trigger class="w-full" [buttonId]="id" [forceInvalid]="invalid()">
        <hlm-select-value [placeholder]="placeholder()" />
      </hlm-select-trigger>
      <hlm-select-content *hlmSelectPortal>
        @for (o of options(); track o.value) {
          <hlm-select-item [value]="o.value">{{ o.label }}</hlm-select-item>
        }
      </hlm-select-content>
    </hlm-select>
  `,
})
export class Select {
  readonly label = input.required<string>();
  readonly hideLabel = input(false, { transform: booleanAttribute });
  readonly options = input.required<Option[]>();
  readonly value = model('');
  readonly disabled = input(false);
  readonly invalid = input(false);
  readonly describedBy = input<string | null>(null);
  readonly id = 'fp-select-' + ++selects;
  readonly placeholder = computed(() => this.options().find((o) => o.value === '')?.label ?? '');
  readonly toLabel = (v: string) => this.options().find((o) => o.value === v)?.label ?? v;
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  constructor() {
    afterRenderEffect(() => {
      const trigger = this.host.nativeElement.querySelector('[data-slot=select-trigger]');
      const invalid = this.invalid();
      const describedBy = this.describedBy();
      if (!trigger) return;
      trigger.toggleAttribute('aria-invalid', invalid);
      if (invalid) trigger.setAttribute('aria-invalid', 'true');
      if (describedBy && invalid) trigger.setAttribute('aria-describedby', describedBy);
      else trigger.removeAttribute('aria-describedby');
    });
  }
}
