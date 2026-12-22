import { HttpErrorResponse } from '@angular/common/http';
import { submit, validate, type FieldTree, type SchemaPath } from '@angular/forms/signals';

type Field = FieldTree<string>;
// API error codes (spec 13: `error.code`, `error.message`, optional `error.hint`) that belong to a field.
export type FieldMap = Partial<Record<string, Field | Field[]>>;

let ids = 0;
export function fieldId(name: string) {
  return 'fp-' + name + '-' + ++ids;
}

// A production branch: any name, but not only spaces; the server checks the rest.
export function branchName(path: SchemaPath<string>) {
  validate(path, ({ value }) =>
    value().trim() ? undefined : { kind: 'required', message: 'Enter a production branch.' },
  );
}

// Shown after the person leaves the field, or at once for a server error.
export function visibleErrors(field: Field) {
  const state = field();
  return state.invalid() && (state.touched() || state.errors().some((e) => e.kind === 'server'));
}

// Attach a server error to the field through Signal Forms submission errors; it clears when the value changes.
function setServerError(field: Field, message: string) {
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
