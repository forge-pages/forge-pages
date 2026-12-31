import { NgTemplateOutlet } from '@angular/common';
import { booleanAttribute, Component, computed, Directive, inject, input, OnDestroy, output } from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideBuilding2,
  lucideExternalLink,
  lucideFingerprint,
  lucideFolderGit2,
  lucideFolderOpen,
  lucideGitBranch,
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
  lucideTag,
  lucideTriangleAlert,
  lucideUsers,
} from '@ng-icons/lucide';
import { HlmAlertImports } from '@spartan-ng/helm/alert';
import { HlmBadge } from '@spartan-ng/helm/badge';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmDialog, HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmEmptyImports } from '@spartan-ng/helm/empty';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmSpinner } from '@spartan-ng/helm/spinner';
import { HlmTooltip } from '@spartan-ng/helm/tooltip';
import { Wire } from '@shared/api/client';
import { Notices } from './notices';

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
      lucideFolderOpen,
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
const bad = new Set(['failed', 'error', 'expired', 'login expired', 'not_owner', 'orphaned']);
const warn = new Set(['pending', 'unverified', 'awaiting verification']);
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
  providers: [provideIcons({ lucideTriangleAlert, lucideInfo })],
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
        [name]="tone() === 'info' ? 'lucideInfo' : 'lucideTriangleAlert'"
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
  readonly tone = input<'warning' | 'error' | 'info'>('warning');
  readonly title = input<string>();
}

// A page on the forge, in a new tab. The server builds every URL; without one only the text is shown. The accessible
// name says what the link leads to and where: "Commit 9fceb02 on github.com". `full` goes in a tooltip, which needs
// the link for keyboard focus.
@Component({
  selector: 'fp-forge-link',
  imports: [HlmButton, HlmTooltip, NgIcon, NgTemplateOutlet],
  providers: [provideIcons({ lucideExternalLink, lucideGitBranch, lucideGitPullRequest, lucideTag })],
  template: `
    @if (!url()) {
      @if (!button()) {
        <ng-container [ngTemplateOutlet]="content" />
      }
    } @else if (button()) {
      <a hlmBtn variant="outline" [href]="url()" target="_blank" rel="noopener noreferrer" [attr.aria-label]="name()"
        >{{ text() }}<ng-icon name="lucideExternalLink" aria-hidden="true"
      /></a>
    } @else {
      <a [href]="url()" target="_blank" rel="noopener noreferrer" [attr.aria-label]="name()" [hlmTooltip]="full() ?? ''"
        ><ng-container [ngTemplateOutlet]="content" /><ng-icon
          name="lucideExternalLink"
          size="12"
          class="ms-1 align-[-2px]!"
          aria-hidden="true"
      /></a>
    }
    <ng-template #content>
      @if (icon(); as icon) {
        <ng-icon [name]="icon" size="14" class="me-1 align-[-3px]!" aria-hidden="true" />
      }
      <span translate="no">{{ text() }}</span></ng-template
    >
  `,
})
export class ForgeLink {
  readonly url = input<string>();
  readonly forge = input.required<string>();
  readonly text = input.required<string>();
  readonly what = input<string>();
  readonly icon = input<string>();
  readonly full = input<string>();
  readonly label = input<string>();
  readonly button = input(false, { transform: booleanAttribute });
  readonly name = computed(() => {
    const name = [this.what(), this.text()].filter(Boolean).join(' ');
    return this.label() ?? (this.text().startsWith(this.forge() + '/') ? name : name + ' on ' + this.forge());
  });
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

// A dialog with a form, open for as long as it is rendered: create it when it opens, so it starts fresh, and
// remove it on `closed`. Its submit button goes in the `actions` slot next to Cancel; Enter in a field submits too.
// It stays open until its request is answered, and shows what went wrong itself.
@Component({
  selector: 'fp-dialog',
  imports: [Alert, HlmDialogImports, HlmFieldImports, HlmButton],
  host: { '[attr.title]': 'null' },
  template: `
    <hlm-dialog #dialog="hlmDialog" state="open" (stateChanged)="changed($event, dialog)" (closed)="removed(dialog)">
      <hlm-dialog-content *hlmDialogPortal="let ctx" class="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-lg">
        <hlm-dialog-header>
          <h2 hlmDialogTitle>{{ title() }}</h2>
          <p hlmDialogDescription>{{ description() }}</p>
        </hlm-dialog-header>
        <form novalidate (submit)="$event.preventDefault(); submitted.emit()">
          <fieldset hlmFieldSet class="min-w-0 gap-4" [disabled]="pending()">
            <ng-content />
            @if (problem(); as text) {
              <fp-alert tone="error">{{ text }}</fp-alert>
            }
            <hlm-dialog-footer>
              <button hlmBtn type="button" variant="outline" hlmDialogClose>Cancel</button>
              <ng-content select="[actions]" />
            </hlm-dialog-footer>
          </fieldset>
        </form>
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class FormDialog implements OnDestroy {
  private readonly notices = inject(Notices);
  readonly title = input.required<string>();
  readonly description = input.required<string>();
  readonly pending = input(false);
  readonly closed = output();
  readonly submitted = output();
  readonly problem = computed(() => {
    const notice = this.notices.latest();
    return notice?.tone === 'error' ? notice.text : undefined;
  });
  // After an error the page is still read again, but nothing can be lost any more.
  private readonly waiting = computed(() => this.pending() && !this.problem());
  constructor() {
    this.notices.dialogs++;
  }
  ngOnDestroy() {
    this.notices.dialogs--;
    if (this.problem()) this.notices.clear();
  }
  // Escape, the backdrop and X would lose the input, or hide that the request still worked.
  changed(state: string, dialog: HlmDialog) {
    if (state !== 'closed') return;
    if (this.waiting()) dialog.open();
    else this.closed.emit();
  }
  // The browser's Back removes every overlay without a state change. This page can stay, when only its list
  // parameters change; the old overlay is still being removed.
  removed(dialog: HlmDialog) {
    if (this.waiting()) setTimeout(() => dialog.open());
    else this.closed.emit();
  }
}

// Avatar fallback: the first letters of up to two words of a name.
export function initials(name: string | undefined | null) {
  const words = (name ?? '')
    .trim()
    .split(/[\s._-]+/)
    .filter(Boolean);
  return (words.length > 1 ? words[0][0] + words[1][0] : (words[0] ?? '?').slice(0, 2)).toUpperCase();
}

// Short commit identifiers keep tables compact; the full value goes in a tooltip.
export function short(sha: string | undefined | null) {
  return (sha ?? '').slice(0, 7);
}

// A Git ref by the name people know it: a branch, tag or pull request with its icon. Any other ref stays as it is.
export function refLabel(ref: string | undefined | null): { what?: string; text: string; icon?: string } {
  const [, kind, name] = (ref ?? '').match(/^refs\/(heads|tags)\/(.+)$/) ?? [];
  const pull = (ref ?? '').match(
    /^refs\/(?:pull\/([1-9]\d*)\/(?:head|merge)|merge-requests\/([1-9]\d*)\/(?:head|merge|train))$/,
  );
  if (pull) return pullLabel(pull[1] ?? pull[2]);
  if (kind === 'heads') return { what: 'Branch', text: name, icon: 'lucideGitBranch' };
  if (kind === 'tags') return { what: 'Tag', text: name, icon: 'lucideTag' };
  return { what: 'Ref', text: ref ?? '' };
}
export function pullLabel(number: number | string) {
  return { text: 'PR ' + number, icon: 'lucideGitPullRequest' };
}

// A CI run by its number, or by its ID on forges without one (GitLab).
export function runLabel(ci: Wire['DeploymentCI'] | undefined) {
  const run = ci?.run_number || ci?.run_id;
  return run ? '#' + run : '';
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
