import { Component, effect, inject, Injectable, signal } from '@angular/core';
import { NgIcon } from '@ng-icons/core';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCheckbox } from '@spartan-ng/helm/checkbox';
import { HlmDialog, HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputGroupImports } from '@spartan-ng/helm/input-group';
import { Copy } from './clipboard';
import { Focus } from './focus';

export type Secret = { label: string; value: string; note?: string };

// Generated credentials the server returns once. They stay in memory until the person says they saved them.
@Injectable({ providedIn: 'root' })
export class Secrets {
  readonly shown = signal<Secret[]>([]);
  show(secrets: Secret[]) {
    this.shown.set(secrets);
  }
  clear() {
    this.shown.set([]);
  }
}

// Only the acknowledgement closes it: Escape and outside presses are ignored, and it reopens after the browser's
// Back, which removes every overlay.
@Component({
  selector: 'fp-secrets-dialog',
  imports: [Copy, HlmButton, HlmCheckbox, HlmDialogImports, HlmFieldImports, HlmInputGroupImports, NgIcon],
  template: `
    <hlm-dialog
      #dialog="hlmDialog"
      (closed)="closed(dialog)"
      [state]="secrets.shown().length ? 'open' : 'closed'"
      [disableClose]="true"
      [closeOnOutsidePointerEvents]="false"
    >
      <hlm-dialog-content *hlmDialogPortal="let ctx" [showCloseButton]="false">
        <hlm-dialog-header>
          <h2 hlmDialogTitle>Save your credentials</h2>
          <p hlmDialogDescription>Shown once. If lost, rotate the password or replace and revoke the credential.</p>
        </hlm-dialog-header>
        @for (secret of secrets.shown(); track secret.label; let i = $index) {
          @if (secret.note) {
            <p>{{ secret.note }}</p>
          }
          <div hlmField>
            <label hlmFieldLabel [for]="'secret-' + i">{{ secret.label }}</label>
            <hlm-input-group>
              <input
                hlmInputGroupInput
                readonly
                autocomplete="off"
                [id]="'secret-' + i"
                [type]="revealed().includes(i) ? 'text' : 'password'"
                [value]="revealed().includes(i) ? secret.value : '••••••••••••'"
              />
              <hlm-input-group-addon align="inline-end">
                <button hlmInputGroupButton (click)="toggle(i)">
                  @if (revealed().includes(i)) {
                    <ng-icon name="lucideEyeOff" aria-hidden="true" />Hide
                  } @else {
                    <ng-icon name="lucideEye" aria-hidden="true" />Reveal
                  }
                </button>
                <button
                  hlmInputGroupButton
                  [fpCopy]="secret.value"
                  [copyLabel]="secret.label"
                  [attr.aria-label]="'Copy ' + secret.label"
                >
                  Copy
                </button>
              </hlm-input-group-addon>
            </hlm-input-group>
          </div>
        }
        <div hlmField orientation="horizontal">
          <hlm-checkbox inputId="secrets-saved" [checked]="saved()" (checkedChange)="saved.set($event)" />
          <label hlmFieldLabel for="secrets-saved">I saved these credentials</label>
        </div>
        <hlm-dialog-footer>
          <button hlmBtn [disabled]="!saved()" (click)="secrets.clear()">Done</button>
        </hlm-dialog-footer>
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class SecretsDialog {
  readonly secrets = inject(Secrets);
  readonly saved = signal(false);
  readonly revealed = signal<number[]>([]);
  constructor() {
    const focus = inject(Focus);
    let open = false;
    effect(() => {
      if (this.secrets.shown().length) {
        this.saved.set(false);
        this.revealed.set([]);
        open = true;
      } else if (open) {
        open = false;
        focus.restore();
      }
    });
  }
  closed(dialog: HlmDialog) {
    // The old overlay is still being removed.
    setTimeout(() => this.secrets.shown().length && dialog.open());
  }
  toggle(i: number) {
    this.revealed.update((a) => (a.includes(i) ? a.filter((x) => x !== i) : [...a, i]));
  }
}
