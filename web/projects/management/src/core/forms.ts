import { Component, computed, Directive, input } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { submit, type FieldTree } from '@angular/forms/signals';

// A text or number form field.
export type Field = FieldTree<string> | FieldTree<number>;
// API error codes (spec 13: `error.code`, `error.message`, optional `error.hint`) that belong to a field.
export type FieldMap = Partial<Record<string, Field | Field[]>>;

let ids = 0;
export function fieldId(name: string) {
  return 'fp-' + name + '-' + ++ids;
}

// Shown after the person leaves the field, or at once for a server error.
export function visibleErrors(field: Field) {
  const state = field();
  return state.invalid() && (state.touched() || state.errors().some((e) => e.kind === 'server'));
}

// Attach a server error to the field through Signal Forms submission errors; it clears when the value changes.
export function setServerError(field: Field, message: string) {
  return submit(field as FieldTree<unknown>, {
    action: async () => ({ kind: 'server', message }),
    ignoreValidators: 'all',
  });
}

// Maps an API error to fields. Returns whether any field took it.
export function applyServerErrors(e: unknown, fields: FieldMap) {
  const detail = e instanceof HttpErrorResponse ? e.error?.error : undefined;
  const target = detail?.code ? fields[detail.code] : undefined;
  if (!target) return false;
  const message = [detail.message, detail.hint].filter(Boolean).join(' ');
  for (const field of [target].flat()) void setServerError(field, message);
  return true;
}

// aria-invalid and aria-describedby for a control bound to a field; pair with <fp-error>.
@Directive({
  selector: '[fpInvalid]',
  host: {
    '[attr.aria-invalid]': 'shown() ? "true" : null',
    '[attr.aria-describedby]': 'shown() ? fpInvalidId() : null',
  },
})
export class Invalid {
  readonly fpInvalid = input.required<Field>();
  readonly fpInvalidId = input.required<string>();
  readonly shown = computed(() => visibleErrors(this.fpInvalid()));
}

// Errors sit inside the field's label for layout; aria-hidden keeps them out of the label's accessible name,
// and the control still announces them as its description through aria-describedby.
@Component({
  selector: 'fp-error',
  template: `
    @if (shown()) {
      <span class="field-error" aria-hidden="true" [id]="id()">
        @for (e of field()().errors(); track $index) {
          {{ e.message }}
        }
      </span>
    }
  `,
})
export class FieldError {
  readonly field = input.required<Field>();
  readonly id = input.required<string>();
  readonly shown = computed(() => visibleErrors(this.field()));
}

export const Fields = [Invalid, FieldError] as const;
