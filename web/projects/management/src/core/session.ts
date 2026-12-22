import { computed, inject, Injectable, signal } from '@angular/core';
import { HttpErrorResponse, HttpInterceptorFn } from '@angular/common/http';
import { QueryClient } from '@tanstack/angular-query';
import { catchError, firstValueFrom, throwError } from 'rxjs';
import { injectApi, Wire } from '@shared/api/client';
import { Confirm } from './confirm';
import { message } from './errors';
import { Notices } from './notices';
import { Secrets } from './secrets';

// Sends the CSRF token, and ends the session once the server no longer accepts it.
export const management: HttpInterceptorFn = (req, next) => {
  const session = inject(Session);
  const key = session.csrf();
  if (!req.url.startsWith('/api/v1/')) throw Error('Invalid API path');
  const setHeaders: Record<string, string> = {};
  if (key && req.method !== 'GET') setHeaders['X-Forge-Pages-CSRF'] = key;
  return next(req.clone({ credentials: 'same-origin', cache: 'no-store', setHeaders })).pipe(
    catchError((err: HttpErrorResponse) => {
      if (key && key === session.csrf() && (err.status === 401 || err.error?.error?.code === 'invalid_csrf'))
        session.end();
      return throwError(() => err);
    }),
  );
};

// Marks a reload after the session ended so Login can say why; holds no account data.
export const ENDED = 'forge-pages.session-ended';

// Who is signed in. The cookie holds the session; the CSRF token stays in memory.
@Injectable({ providedIn: 'root' })
export class Session {
  private readonly api = injectApi();
  private readonly cache = inject(QueryClient);
  private readonly confirm = inject(Confirm);
  private readonly notices = inject(Notices);
  private readonly secrets = inject(Secrets);
  private readonly current = signal<Wire['BrowserSession'] | undefined>(undefined);
  readonly csrf = computed(() => this.current()?.csrf_token);
  readonly account = computed(() => this.current()?.account);
  readonly admin = computed(() => this.account()?.role === 'admin');
  // Reads the session, also to notice that it was replaced or that the role changed.
  async refresh() {
    try {
      const next = await firstValueFrom(this.api.get('/api/v1/auth/session'));
      if (this.current() && next.csrf_token !== this.csrf()) {
        this.end();
        return;
      }
      if (this.current() && next.account.role !== this.account()?.role) {
        this.cache.clear();
        location.reload();
        return;
      }
      // Signed in again elsewhere: Login never got to show the notice.
      if (!this.current()) sessionStorage.removeItem(ENDED);
      this.current.set(next);
    } catch (e) {
      if (!(e instanceof HttpErrorResponse && e.status === 401)) this.notices.fail(message(e));
    }
  }
  // An explicit sign-out opens Login; an expired or replaced session signs in again on the same page.
  end(signedOut = false) {
    this.current.set(undefined);
    this.cache.clear();
    this.secrets.clear();
    this.confirm.answer(false);
    if (signedOut) location.replace('/login');
    else {
      sessionStorage.setItem(ENDED, '1');
      location.replace(location.pathname + location.search);
    }
  }
}
