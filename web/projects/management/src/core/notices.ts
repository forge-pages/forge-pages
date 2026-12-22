import { Injectable, signal } from '@angular/core';

// A toast: success confirms what happened, everything else is a problem to act on. Never carries secrets.
export type Notice = { tone: 'success' | 'error'; text: string };

@Injectable({ providedIn: 'root' })
export class Notices {
  readonly latest = signal<Notice | undefined>(undefined);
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
