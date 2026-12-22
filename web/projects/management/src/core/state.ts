import { afterNextRender, computed, inject, Injectable, Injector, signal } from '@angular/core';
import { HttpErrorResponse, HttpInterceptorFn } from '@angular/common/http';
import { Router } from '@angular/router';
import { hashKey, injectQuery, QueryClient } from '@tanstack/angular-query';
import { Observable, firstValueFrom, catchError, throwError } from 'rxjs';
import { injectApi, Wire } from '@shared/api/client';

export const management: HttpInterceptorFn = (req, next) => {
  const state = inject(State);
  const key = state.session()?.csrf_token;
  if (!req.url.startsWith('/api/v1/')) throw Error('Invalid API path');
  const setHeaders: Record<string, string> = {};
  if (key && req.method !== 'GET') setHeaders['X-Forge-Pages-CSRF'] = key;
  return next(req.clone({ credentials: 'same-origin', cache: 'no-store', setHeaders })).pipe(
    catchError((err: HttpErrorResponse) => {
      if (
        key &&
        key === state.session()?.csrf_token &&
        (err.status === 401 || err.error?.error?.code === 'invalid_csrf')
      )
        state.end();
      return throwError(() => err);
    }),
  );
};

// Marks a reload after the session ended so Login can say why; holds no account data.
export const ENDED = 'forge-pages.session-ended';

export function inviteFragment(url: URL) {
  if (url.pathname !== '/login' || !url.hash) return '';
  const code = new URLSearchParams(url.hash.slice(1)).get('invite');
  return code && /^[a-zA-Z0-9_-]{1,64}$/.test(code) ? code : null;
}
export function readInvite() {
  const url = new URL(location.href);
  const code = inviteFragment(url);
  if (url.hash) history.replaceState(null, '', url.pathname + url.search);
  return code;
}
// A toast: success confirms what happened, everything else is a problem to act on.
export type Notice = { tone: 'success' | 'error'; text: string };

// Whether two query keys read the same list with different parameters (the trailing object).
function sameList(a: readonly unknown[], b: readonly unknown[]) {
  const params = (key: readonly unknown[]) => typeof key.at(-1) === 'object';
  return params(a) && params(b) && hashKey(a.slice(0, -1)) === hashKey(b.slice(0, -1));
}
// Why signing in or linking failed. The server only sends the code back (?error=), so nothing from the URL is shown.
const loginErrors: Record<string, string> = {
  invite_invalid: 'Invalid, expired or already used invite. Ask an admin for a new code.',
  not_invited: 'This forge identity has no account here. Enter an invite code to create one.',
  identity_linked: 'This forge identity is already linked to another account. Unlink it there first.',
  login_disabled: 'This server has no login configured for that forge. Ask the operator.',
  login_busy: 'Too many sign-ins at once. Try again in a moment.',
};
export function loginError(code: string) {
  return loginErrors[code] ?? 'The forge login was cancelled, failed or expired. Try again.';
}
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

@Injectable({ providedIn: 'root' })
export class State {
  readonly api = injectApi();
  readonly cache = inject(QueryClient);
  readonly router = inject(Router);
  readonly injector = inject(Injector);
  // The control that started the current confirmation or write; focus returns to it afterwards.
  private opener: Element | null = null;
  readonly session = signal<Wire['BrowserSession'] | undefined>(undefined);
  readonly account = computed(() => this.session()?.account);
  readonly admin = computed(() => this.account()?.role === 'admin');
  readonly notice = signal<Notice | undefined>(undefined);
  // The value copied last, for a moment, so its button can show a check.
  readonly copied = signal('');
  readonly pending = signal(false);
  readonly invite = signal(readInvite());
  readonly secrets = signal<[string, string][]>([]);
  readonly confirmation = signal<
    { title: string; detail: string; name: string; danger: boolean; resolve: (ok: boolean) => void } | undefined
  >(undefined);
  readonly info = injectQuery(() => ({
    queryKey: ['server'],
    queryFn: () => firstValueFrom(this.api.get('/api/v1/server')),
  }));
  readonly forges = injectQuery(() => ({
    queryKey: ['forges'],
    queryFn: () => firstValueFrom(this.api.get('/api/v1/forges')),
  }));
  readonly loginForges = computed(() => this.forges.data()?.filter((f) => f.login) ?? []);
  readonly command = computed(() => 'git pages login --server ' + (this.info.data()?.public_url ?? location.origin));
  readonly me = this.query(
    ['me'],
    () => this.api.get('/api/v1/me'),
    () => !!this.account(),
  );
  async init() {
    try {
      const next = await firstValueFrom(this.api.get('/api/v1/auth/session'));
      if (this.session() && next.csrf_token !== this.session()?.csrf_token) {
        this.end();
        return;
      }
      if (this.session() && next.account.role !== this.account()?.role) {
        this.cache.clear();
        location.reload();
        return;
      }
      this.session.set(next);
    } catch (e) {
      if (!(e instanceof HttpErrorResponse && e.status === 401)) this.fail(message(e));
    }
  }
  succeed(text: string) {
    this.notice.set({ tone: 'success', text });
  }
  fail(text: string) {
    this.notice.set({ tone: 'error', text });
  }
  // An explicit sign-out opens Login; an expired or replaced session signs in again on the same page.
  end(signedOut = false) {
    this.session.set(undefined);
    this.cache.clear();
    this.secrets.set([]);
    this.invite.set('');
    this.answer(false);
    if (signedOut) location.replace('/login');
    else {
      sessionStorage.setItem(ENDED, '1');
      location.replace(location.pathname + location.search);
    }
  }
  query<T>(
    resource: string[] | (() => unknown[]),
    request: () => Observable<T>,
    enabled = () => true,
    poll?: (v: T) => boolean,
  ) {
    return injectQuery(() => {
      const queryKey = [this.account()?.id, ...(typeof resource === 'function' ? resource() : resource)];
      return {
        queryKey,
        enabled: !!this.account() && enabled(),
        queryFn: () => firstValueFrom(request()),
        // Searching, sorting and paging keep the rows on screen until the new ones arrive.
        placeholderData: (previous: unknown, query?: { queryKey: readonly unknown[] }) =>
          (query && sameList(query.queryKey, queryKey) ? previous : undefined) as never,
        refetchInterval: (q: { state: { data?: T } }) => (q.state.data && poll?.(q.state.data) ? 15000 : false),
      };
    });
  }
  // With `name`, the person has to type it. `danger` marks what can't be undone.
  confirm(title: string, detail: string, options: { name?: string; danger?: boolean } = {}) {
    const name = options.name ?? '';
    const danger = options.danger ?? !!name;
    this.opener = document.activeElement;
    return new Promise<boolean>((resolve) => this.confirmation.set({ title, detail, name, danger, resolve }));
  }
  answer(ok: boolean) {
    if (!ok) this.opener = null;
    this.confirmation()?.resolve(ok);
    this.confirmation.set(undefined);
  }
  async copy(value: string) {
    try {
      await navigator.clipboard.writeText(value);
      this.succeed('Copied.');
      this.copied.set(value);
      setTimeout(() => this.copied.update((v) => (v === value ? '' : v)), 1500);
    } catch {
      this.fail('Clipboard unavailable. Select the value to copy it.');
    }
  }
  // Return focus to the opener once it is enabled again, or to the main region when it is gone.
  restoreFocus(opener = this.opener) {
    this.opener = null;
    afterNextRender(
      () => {
        if (document.activeElement && document.activeElement !== document.body) return;
        if (opener instanceof HTMLElement && opener.isConnected && !opener.matches(':disabled')) opener.focus();
        else document.getElementById('content')?.focus();
      },
      { injector: this.injector },
    );
  }
  // After a server validation error, focus the first field that reports it.
  focusInvalid() {
    this.opener = null;
    afterNextRender(() => document.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus(), {
      injector: this.injector,
    });
  }
  // Secret-bearing requests bypass the mutation cache entirely, including mutation variables.
  // `toFields` attaches a validation error to form fields (core/forms.ts) and reports whether it did.
  // `success` may return what to say instead of "Saved.", or false to say nothing.
  async write<T>(
    request: Observable<T>,
    success?: (data: T) => string | false | void,
    toFields?: (e: unknown) => boolean,
  ) {
    if (this.pending()) return;
    const opener = this.opener ?? document.activeElement;
    const session = this.session();
    let invalidField = false;
    this.pending.set(true);
    this.notice.set(undefined);
    try {
      const data = await firstValueFrom(request);
      if (this.session()?.csrf_token !== session?.csrf_token) return;
      const text = success?.(data) ?? 'Saved.';
      if (text) this.succeed(text);
    } catch (e) {
      if (e instanceof HttpErrorResponse && e.status === 403) await this.init();
      if (toFields?.(e)) {
        this.fail('Check the highlighted field.');
        invalidField = true;
        return;
      }
      this.fail(
        message(e) +
          (e instanceof HttpErrorResponse && e.status > 0 && e.status < 500
            ? ''
            : ' Check the result before retrying. Rotate any lost password or replace and revoke a lost credential.'),
      );
    } finally {
      await this.cache.invalidateQueries();
      this.pending.set(false);
      // The credentials dialog restores focus itself when it closes.
      if (this.secrets().length) this.opener = opener;
      else if (invalidField) this.focusInvalid();
      else this.restoreFocus(opener);
    }
  }
  login(forge: string, link = false) {
    // Come back to this page, without the reason an earlier attempt failed. After a failed sign-in, Login knows
    // the page through `return_to`; the server checks it.
    const query = new URLSearchParams(location.search);
    query.delete('error');
    const route =
      location.pathname === '/login' || location.pathname === '/'
        ? (query.get('return_to') ?? '/projects')
        : location.pathname + (query.size ? '?' + query : '');
    const invite = link ? undefined : this.invite()?.trim() || undefined;
    return this.write(
      this.api.post('/api/v1/auth/browser', {
        body: { forge, intent: link ? 'link' : 'login', invite, return_to: route },
      }),
      (result) => {
        this.invite.set(''); // kept until now, so a failed start doesn't lose the code
        location.assign(result.authorization_url);
        return false;
      },
    );
  }
  logout() {
    return this.write(this.api.post('/api/v1/auth/logout'), () => {
      this.end(true);
      return false;
    });
  }
}
