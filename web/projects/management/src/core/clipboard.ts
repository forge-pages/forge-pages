import { Component, computed, inject, Injectable, input, signal } from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideCheck, lucideCopy } from '@ng-icons/lucide';
import { Notices } from './notices';

@Injectable({ providedIn: 'root' })
export class Clipboard {
  private readonly notices = inject(Notices);
  // The value copied last, for a moment, so its button can show a check.
  readonly copied = signal('');
  async copy(value: string) {
    try {
      await navigator.clipboard.writeText(value);
      this.notices.succeed('Copied.');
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
  providers: [provideIcons({ lucideCheck, lucideCopy })],
  host: { type: 'button', '(click)': 'clipboard.copy(fpCopy())' },
  template: `<ng-icon [name]="copied() ? 'lucideCheck' : 'lucideCopy'" aria-hidden="true" /><ng-content />`,
})
export class Copy {
  readonly clipboard = inject(Clipboard);
  readonly fpCopy = input.required<string>();
  readonly copied = computed(() => this.clipboard.copied() === this.fpCopy());
}
