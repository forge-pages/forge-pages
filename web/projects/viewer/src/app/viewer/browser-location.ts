import { DOCUMENT } from '@angular/common';
import { Injectable, inject } from '@angular/core';

/**
 * Full-page navigations away from the app (to the site, or to the forge). Wrapped so tests can observe
 * them without leaving the page.
 */
@Injectable({ providedIn: 'root' })
export class BrowserLocation {
  private readonly location = inject(DOCUMENT).location;

  /** Leaves for a one-time redirect target; replace() keeps the code out of the history. */
  replace(url: string): void {
    this.location.replace(url);
  }

  assign(url: string): void {
    this.location.assign(url);
  }
}
