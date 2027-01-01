import { Component, computed, inject, Injectable, input, signal } from '@angular/core';
import { NgIcon } from '@ng-icons/core';
import { Notices } from './notices';

@Injectable({ providedIn: 'root' })
export class Clipboard {
  private readonly notices = inject(Notices);
  // The value copied last, for a moment, so its button can show a check.
  readonly copied = signal('');
  async copy(value: string, label?: string) {
    try {
      await navigator.clipboard.writeText(value);
      this.notices.succeed(label ? 'Copied ' + label + '.' : 'Copied.');
      this.copied.set(value);
      setTimeout(() => this.copied.update((v) => (v === value ? '' : v)), 1500);
    } catch {
      this.notices.fail('Clipboard unavailable. Select the value to copy it.');
    }
  }
}

// Makes a Spartan button copy a value: <button hlmBtn [fpCopy]="address">Copy</button>.
@Component({
  selector: 'button[fpCopy]',
  imports: [NgIcon],
  host: { type: 'button', '(click)': 'clipboard.copy(fpCopy(), copyLabel())' },
  template: `@if (copied()) {
      <ng-icon name="lucideCheck" aria-hidden="true" />
    } @else {
      <ng-icon name="lucideCopy" aria-hidden="true" />
    }
    <ng-content />`,
})
export class Copy {
  readonly clipboard = inject(Clipboard);
  readonly copyLabel = input<string>();
  readonly fpCopy = input.required<string>();
  readonly copied = computed(() => this.clipboard.copied() === this.fpCopy());
}
