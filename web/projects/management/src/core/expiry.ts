import { Component, computed, input, inject, Injectable } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { interval, map } from 'rxjs';
import { DatePipe } from '@angular/common';
import { NgIcon } from '@ng-icons/core';

// Share one clock across the rows so a session left open never shows a frozen countdown.
@Injectable({ providedIn: 'root' })
class MinuteClock {
  readonly now = toSignal(interval(60000).pipe(map(() => Date.now())), { initialValue: Date.now() });
}

export function durationMillis(value: string) {
  const units: Record<string, number> = { d: 86400000, h: 3600000, m: 60000, s: 1000, ms: 1 };
  const text = value.trim();
  if (!/^(?:\d+d)?(?:\d+(?:\.\d+)?(?:ms|h|m|s))*$/.test(text)) return;
  let total = 0;
  for (const [, amount, unit] of text.matchAll(/(\d+(?:\.\d+)?)(ms|d|h|m|s)/g)) total += Number(amount) * units[unit];
  if (total > 0 && total <= 9223372036854) return total;
  return;
}

@Component({
  selector: 'fp-expiry',
  imports: [DatePipe, NgIcon],
  template: `
    @if (estimate(); as date) {
      <span class="text-xs text-muted-foreground">Expires around {{ date | date: 'medium' }}</span>
    }
    @if (warning(); as message) {
      <span class="flex items-center gap-1 text-warning"
        ><ng-icon name="lucideTriangleAlert" aria-hidden="true" />{{ message }}</span
      >
    }
  `,
})
export class Expiry {
  private readonly now = inject(MinuteClock).now;
  readonly duration = input('');
  readonly expires = input<string>();
  readonly estimate = computed(() => {
    const duration = durationMillis(this.duration());
    return duration ? this.now() + duration : undefined;
  });
  readonly warning = computed(() => {
    const end = this.expires();
    if (!end) return;
    const minutes = Math.ceil((Date.parse(end) - this.now()) / 60000);
    if (minutes <= 0) return 'Expired';
    if (minutes <= 60) return 'Expires in ' + minutes + ' min';
    if (minutes <= 1440) return 'Expires in ' + Math.ceil(minutes / 60) + ' h';
    return;
  });
}
