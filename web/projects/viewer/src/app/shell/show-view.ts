import { Injector, afterNextRender } from '@angular/core';
import { Title } from '@angular/platform-browser';

/**
 * Names the view a page now shows in the document title and, after the next render, runs `focus`, which
 * usually focuses the view's heading so screen readers announce the change. Without `focus` nothing moves.
 */
export function showView(title: Title, name: string, injector: Injector, focus?: () => void): void {
  title.setTitle(`${name} · forge-pages`);
  if (focus) {
    afterNextRender(focus, { injector });
  }
}
