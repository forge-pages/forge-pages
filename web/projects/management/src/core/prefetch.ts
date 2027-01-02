import { DestroyRef, Directive, inject, output } from '@angular/core';

// Emits when someone is about to follow a link: the pointer rests on it, it is pressed or gets focus.
@Directive({
  selector: '[fpPrefetch]',
  host: {
    '(pointerenter)': 'wait()',
    '(pointerleave)': 'cancel()',
    '(pointerdown)': 'run()',
    '(focus)': 'wait()',
    '(blur)': 'cancel()',
  },
})
export class Prefetch {
  readonly fpPrefetch = output();
  private timer?: ReturnType<typeof setTimeout>;
  constructor() {
    inject(DestroyRef).onDestroy(() => this.cancel());
  }
  // Moving or tabbing across a list must not read every row.
  wait() {
    this.cancel();
    this.timer = setTimeout(() => this.run(), 60);
  }
  cancel() {
    clearTimeout(this.timer);
  }
  run() {
    this.cancel();
    this.fpPrefetch.emit();
  }
}
