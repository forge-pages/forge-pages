import { afterNextRender, inject, Injectable, Injector } from '@angular/core';

// Where keyboard focus goes after a confirmation, a write or the credentials dialog.
@Injectable({ providedIn: 'root' })
export class Focus {
  private readonly injector = inject(Injector);
  private opener: Element | null = null;
  // Keep the control that starts something, before a dialog takes the focus from it.
  remember(opener = document.activeElement) {
    this.opener = opener;
  }
  forget() {
    this.opener = null;
  }
  current() {
    return this.opener ?? document.activeElement;
  }
  // Return to the opener once it is enabled again, or to the main region when it is gone.
  restore(opener = this.opener) {
    this.opener = null;
    afterNextRender(
      () => {
        if (document.activeElement && document.activeElement !== document.body) return;
        if (opener instanceof HTMLElement && opener.isConnected && !opener.matches(':disabled')) opener.focus();
        else document.getElementById('content')?.focus();
      },
      { injector: this.injector },
    );
  }
  // After a server validation error, go to the first field that reports it.
  toInvalid() {
    this.opener = null;
    afterNextRender(() => document.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus(), {
      injector: this.injector,
    });
  }
}
