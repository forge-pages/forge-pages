import { Component, computed, input, linkedSignal } from '@angular/core';
import { DatePipe } from '@angular/common';
import { FormField, form, validate } from '@angular/forms/signals';
import { Fields, fieldId } from '../core/forms';
import { HlmInput } from '@spartan-ng/helm/input';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmCheckbox } from '@spartan-ng/helm/checkbox';
import { Wire } from '@shared/api/client';
import { State } from '../core/state';
import { Select, type Option } from '../core/select';
import { Alert } from '../core/ui';

export function passwordLengthError(password: string) {
  return Array.from(password).length < 8 || new TextEncoder().encode(password).length > 256
    ? 'Use at least 8 characters and at most 256 bytes.'
    : '';
}
// Server codes for a rejected password, attached to the password field of the editor that sent one.
export const passwordCodes = ['password_too_short', 'password_too_long', 'invalid_password', 'password_required'];
export function passwordFields(...editors: (Access | undefined)[]) {
  const manual = editors.filter((e) => e?.setsPassword() && !e.model().generate) as Access[];
  return Object.fromEntries(passwordCodes.map((code) => [code, manual.map((e) => e.fields.password)]));
}
export function credentials(s: State, v: Wire['ProjectWriteResult']) {
  const values: [string, string][] = [];
  if (v.production_password) values.push(['Production password', v.production_password]);
  if (v.preview_password) values.push(['Preview password', v.preview_password]);
  s.secrets.set(values);
}

// What a change does to who can read a site, one sentence per consequence; shown before it is saved.
export function consequences(
  editor: Access,
  about: { repoPrivate?: boolean; overrides?: number; existing?: string } = {},
): string[] {
  const update = editor.value();
  if (!update) return [];
  const from = editor.current()?.effective,
    parent = editor.inherited(),
    to = update.mode === 'inherit' ? parent : update.mode;
  const lines = [
    update.mode === 'password' && from === 'password'
      ? editor.label() + ': the current password stops working.'
      : editor.label() +
        ': ' +
        (from ? from + ' → ' : '') +
        (update.mode === 'inherit' ? editor.parent() + (parent ? ' (' + parent + ')' : '') : update.mode) +
        '.',
  ];
  if (from === 'password' && to !== 'password') lines.push('The password no longer protects it.');
  if (to === 'public' && about.repoPrivate !== false)
    lines.push(
      about.repoPrivate
        ? 'The repository is private: this publishes the built site to anyone.'
        : 'Anyone can read it, even if the repository is private.',
    );
  if (update.mode === 'inherit' && !parent) lines.push('The ' + editor.parent() + ' may let more people in.');
  if (about.existing) lines.push(about.existing);
  if (about.overrides)
    lines.push(
      about.overrides === 1
        ? 'One preview with its own access keeps it.'
        : about.overrides + ' previews with their own access keep it.',
    );
  return lines;
}

// True of every access change; ends the confirmation.
export const sessionsNote = 'Signed-in viewers may have to sign in again. Project tokens keep their read access.';

// One environment's access as a field set: the configured mode, what it means and the password fields.
@Component({
  selector: 'fp-access',
  imports: [FormField, HlmInput, HlmFieldImports, HlmCheckbox, Fields, DatePipe, Select, Alert],
  host: { class: 'block min-w-0' },
  template: `
    <fieldset hlmFieldSet class="gap-4">
      <div class="grid gap-2">
        <fp-select [label]="label() + ' access'" [options]="modes()" [formField]="fields.mode" />
        <p hlmFieldDescription>
          {{ hint() }}
          @if (current()?.pending) {
            <br />Set before the first deployment; expires {{ current()?.pending_expires_at | date }}.
          }
        </p>
      </div>
      @if (!value()) {
        @for (note of current()?.warnings; track note) {
          <fp-alert>{{ note }}</fp-alert>
        }
      }
      @if (canRotate()) {
        <div hlmField orientation="horizontal">
          <hlm-checkbox
            [inputId]="ids.rotate"
            [checked]="model().rotate"
            (checkedChange)="fields.rotate().value.set($event)"
          />
          <label hlmFieldLabel [for]="ids.rotate">Set a new password</label>
        </div>
      }
      @if (setsPassword()) {
        <div hlmField orientation="horizontal">
          <hlm-checkbox
            [inputId]="ids.generate"
            [checked]="model().generate"
            (checkedChange)="fields.generate().value.set($event)"
          />
          <label hlmFieldLabel [for]="ids.generate">Generate password</label>
        </div>
        @if (!model().generate) {
          <div hlmField>
            <label hlmFieldLabel [for]="ids.password + '-input'">New password</label>
            <input
              hlmInput
              type="password"
              autocomplete="new-password"
              [id]="ids.password + '-input'"
              [formField]="fields.password"
              [fpInvalid]="fields.password"
              [fpInvalidId]="ids.password"
            />
            <fp-error [field]="fields.password" [id]="ids.password" />
          </div>
          <div hlmField>
            <label hlmFieldLabel [for]="ids.repeat + '-input'">Repeat password</label>
            <input
              hlmInput
              type="password"
              autocomplete="new-password"
              [id]="ids.repeat + '-input'"
              [formField]="fields.repeat"
              [fpInvalid]="fields.repeat"
              [fpInvalidId]="ids.repeat"
            />
            <fp-error [field]="fields.repeat" [id]="ids.repeat" />
          </div>
        }
      }
    </fieldset>
  `,
})
export class Access {
  readonly label = input.required<string>();
  readonly current = input<Wire['EnvironmentAccess']>();
  // What inheriting follows, and its mode when that is known.
  readonly parent = input('server default');
  readonly parentMode = input<string>();
  readonly configured = computed(() => this.current()?.configured || 'inherit');
  readonly inherited = computed(
    () => this.parentMode() ?? (this.configured() === 'inherit' ? this.current()?.effective : undefined),
  );
  // Starts from what is configured; a refetch that changes nothing keeps edits.
  readonly model = linkedSignal(() => ({
    mode: this.configured(),
    rotate: false,
    generate: true,
    password: '',
    repeat: '',
  }));
  readonly canRotate = computed(() => this.configured() === 'password' && this.model().mode === 'password');
  readonly setsPassword = computed(
    () => this.model().mode === 'password' && (!this.canRotate() || this.model().rotate),
  );
  readonly fields = form(this.model, (p) => {
    const manual = () => this.setsPassword() && !this.model().generate;
    validate(p.password, ({ value }) => {
      const message = manual() ? passwordLengthError(value()) : '';
      return message ? { kind: 'length', message } : undefined;
    });
    validate(p.repeat, ({ value, valueOf }) =>
      manual() && value() !== valueOf(p.password) ? { kind: 'mismatch', message: 'Passwords must match.' } : undefined,
    );
  });
  readonly ids = {
    rotate: fieldId('rotate'),
    password: fieldId('password'),
    repeat: fieldId('repeat'),
    generate: fieldId('generate'),
  };
  readonly modes = computed<Option[]>(() => [
    { value: 'inherit', label: this.parent().charAt(0).toUpperCase() + this.parent().slice(1) },
    { value: 'public', label: 'Public' },
    { value: 'private', label: 'Private' },
    { value: 'password', label: 'Password' },
  ]);
  readonly hint = computed(() => {
    const { mode } = this.model();
    const known = this.inherited();
    if (mode === 'inherit') return 'Follows the ' + this.parent() + (known ? ', currently ' + known : '') + '.';
    if (mode === 'public') return 'Anyone can read the site.';
    if (mode === 'private') return 'Only people with explicit read access to the repository.';
    return 'Anyone who knows the shared password.';
  });
  // Blocks submission while a manual password is invalid, including a server rejection.
  readonly error = computed(() =>
    this.setsPassword() && !this.model().generate
      ? ([...this.fields.password().errors(), ...this.fields.repeat().errors()][0]?.message ?? '')
      : '',
  );
  // The change to send; undefined when nothing changes.
  readonly value = computed<Wire['AccessUpdate'] | undefined>(() => {
    const { mode, generate, password } = this.model();
    if (this.setsPassword()) return generate ? { mode, generate_password: true } : { mode, password };
    return mode === this.configured() ? undefined : { mode };
  });
  clear() {
    this.model.set({ mode: this.configured(), rotate: false, generate: true, password: '', repeat: '' });
  }
  // Typed passwords leave memory as soon as a request is sent; the chosen policy stays for a retry.
  clearSecrets() {
    this.model.update((m) => ({ ...m, password: '', repeat: '' }));
  }
}
