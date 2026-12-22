import { Injectable, signal } from '@angular/core';

// A toast: success confirms what happened, everything else is a problem to act on. Never carries secrets.
export type Notice = { tone: 'success' | 'error'; text: string };

@Injectable({ providedIn: 'root' })
export class Notices {
  readonly latest = signal<Notice | undefined>(undefined);
  // Open form dialogs. They show problems themselves: the page behind them, toasts included, is hidden from
  // screen readers.
  dialogs = 0;
  succeed(text: string) {
    this.latest.set({ tone: 'success', text });
  }
  fail(text: string) {
    this.latest.set({ tone: 'error', text });
  }
  clear() {
    this.latest.set(undefined);
  }
}
