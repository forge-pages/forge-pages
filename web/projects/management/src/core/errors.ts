import { HttpErrorResponse } from '@angular/common/http';

// The server is unreachable or failing: what was loaded before is still the best answer, unlike after a refusal.
export function temporary(e: unknown) {
  return e instanceof HttpErrorResponse && (e.status === 0 || e.status >= 500);
}
export function message(e: unknown) {
  const detail = e instanceof HttpErrorResponse ? e.error?.error : undefined;
  return detail?.message
    ? [detail.message, detail.hint].filter(Boolean).join(' ')
    : 'Could not reach the server. Check your connection.';
}
