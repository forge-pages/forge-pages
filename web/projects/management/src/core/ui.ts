import { Component, input } from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideBoxes,
  lucideFingerprint,
  lucideFolderGit2,
  lucideGitPullRequest,
  lucideGlobe,
  lucideKeyRound,
  lucideMail,
  lucideMapPinOff,
  lucideMonitorSmartphone,
  lucideRocket,
  lucideSearchX,
  lucideShieldCheck,
  lucideUsers,
} from '@ng-icons/lucide';

// The one empty state: a muted icon, a short title, one line of explanation, then the primary action as a
// button with secondary links beneath (projected with the `actions` and `links` attributes).
@Component({
  selector: 'fp-empty',
  imports: [NgIcon],
  providers: [
    provideIcons({
      lucideBoxes,
      lucideFingerprint,
      lucideFolderGit2,
      lucideGitPullRequest,
      lucideGlobe,
      lucideKeyRound,
      lucideMail,
      lucideMapPinOff,
      lucideMonitorSmartphone,
      lucideRocket,
      lucideSearchX,
      lucideShieldCheck,
      lucideUsers,
    }),
  ],
  template: `
    <ng-icon [name]="icon()" size="28" aria-hidden="true" />
    <p class="empty-title">{{ title() }}</p>
    <p class="empty-text"><ng-content /></p>
    <div class="empty-actions"><ng-content select="[actions]" /></div>
    <div class="empty-links"><ng-content select="[links]" /></div>
  `,
})
export class Empty {
  readonly icon = input.required<string>();
  readonly title = input.required<string>();
}

// Semantic color only where the value needs attention; everything else is a neutral badge.
const bad = new Set(['failed', 'error', 'expired', 'revoked', 'login expired', 'not_owner', 'orphaned']);
const warn = new Set(['pending', 'unverified', 'awaiting verification', 'renewal error']);
export function tone(value: string | undefined | null) {
  const v = (value ?? '').toLowerCase();
  return bad.has(v) ? 'badge bad' : warn.has(v) ? 'badge warn' : 'badge';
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
