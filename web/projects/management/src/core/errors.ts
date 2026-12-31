import { HttpErrorResponse } from '@angular/common/http';

// The server is unreachable or failing: what was loaded before is still the best answer, unlike after a refusal.
export function temporary(e: unknown) {
  return e instanceof HttpErrorResponse && (e.status === 0 || e.status >= 500);
}
// What a query loaded, until the server refuses it: what was deleted or became private must not stay on screen.
export function current<T>(query: { data: () => T; error: () => unknown }) {
  const error = query.error();
  return error && !temporary(error) ? undefined : query.data();
}
// The server's code for what went wrong.
export function errorCode(e: unknown): string | undefined {
  return e instanceof HttpErrorResponse ? e.error?.error?.code : undefined;
}
export function message(e: unknown) {
  const detail = e instanceof HttpErrorResponse ? e.error?.error : undefined;
  return detail?.message
    ? [detail.message, detail.hint].filter(Boolean).join(' ')
    : 'Could not reach the server. Check your connection.';
}
