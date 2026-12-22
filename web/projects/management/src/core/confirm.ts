import { Component, effect, inject, Injectable, signal } from '@angular/core';
import { HlmAlertDialogImports } from '@spartan-ng/helm/alert-dialog';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInput } from '@spartan-ng/helm/input';
import { Focus } from './focus';

type Question = { title: string; detail: string; name: string; danger: boolean; resolve: (ok: boolean) => void };

// Asks before something consequential happens. One question at a time.
@Injectable({ providedIn: 'root' })
export class Confirm {
  private readonly focus = inject(Focus);
  readonly question = signal<Question | undefined>(undefined);
  // With `name`, the person has to type it. `danger` marks what can't be undone.
  ask(title: string, detail: string, options: { name?: string; danger?: boolean } = {}) {
    const name = options.name ?? '';
    const danger = options.danger ?? !!name;
    this.focus.remember();
    return new Promise<boolean>((resolve) => this.question.set({ title, detail, name, danger, resolve }));
  }
  answer(ok: boolean) {
    if (!ok) this.focus.forget();
    this.question()?.resolve(ok);
    this.question.set(undefined);
  }
}

@Component({
  selector: 'fp-confirm-dialog',
  imports: [HlmAlertDialogImports, HlmFieldImports, HlmInput],
  template: `
    <hlm-alert-dialog
      [state]="confirm.question() ? 'open' : 'closed'"
      (stateChanged)="closed($event)"
      (closed)="closed('closed')"
    >
      <hlm-alert-dialog-content *hlmAlertDialogPortal="let ctx">
        @if (confirm.question(); as q) {
          <hlm-alert-dialog-header>
            <h2 hlmAlertDialogTitle>{{ q.title }}</h2>
            <p hlmAlertDialogDescription class="whitespace-pre-line">{{ q.detail }}</p>
          </hlm-alert-dialog-header>
          @if (q.name) {
            <div hlmField>
              <label hlmFieldLabel for="confirm-name">Type {{ q.name }} to confirm</label>
              <input
                hlmInput
                id="confirm-name"
                autocomplete="off"
                spellcheck="false"
                (input)="typed.set($event.target.value)"
                (keydown.enter)="typed() === q.name && confirm.answer(true)"
              />
            </div>
          }
          <hlm-alert-dialog-footer>
            <button hlmAlertDialogCancel (click)="confirm.answer(false)">Cancel</button>
            <button
              hlmAlertDialogAction
              [variant]="q.danger ? 'destructive' : 'default'"
              [disabled]="typed() !== q.name"
              (click)="confirm.answer(true)"
            >
              Confirm
            </button>
          </hlm-alert-dialog-footer>
        }
      </hlm-alert-dialog-content>
    </hlm-alert-dialog>
  `,
})
export class ConfirmDialog {
  readonly confirm = inject(Confirm);
  readonly typed = signal('');
  constructor() {
    effect(() => {
      if (this.confirm.question()) this.typed.set('');
    });
  }
  // Escape closes the dialog, and so does the browser's Back, without a state change. Only answer when the
  // question is still waiting.
  closed(state: string) {
    if (state === 'closed' && this.confirm.question()) this.confirm.answer(false);
  }
}
