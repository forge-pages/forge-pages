import { QueryClient } from '@tanstack/angular-query';
import { injectApi } from '@shared/api/client';
import type { Observable } from 'rxjs';
import { HttpErrorResponse, HttpHeaders } from '@angular/common/http';
import { inject, Injectable } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import type {
  ViewerErrorCode,
  ViewerLogoutInfo,
  ViewerLogoutScope,
  ViewerOAuthStart,
  ViewerRedirect,
  ViewerSession,
  ViewerTransaction,
} from './viewer-types';

/** A failed viewer API call, reduced to what the UI needs. Never carries request bodies. */
export class ViewerApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: ViewerErrorCode,
    message: string,
    /** Seconds from the Retry-After header, if any. */
    readonly retryAfter: number | undefined,
  ) {
    super(message);
    this.name = 'ViewerApiError';
  }
}

/** Reduces any failure of a viewer API call to a ViewerApiError; anything unknown is a network error. */
export function toApiError(err: unknown): ViewerApiError {
  if (err instanceof ViewerApiError) {
    return err;
  }
  if (!(err instanceof HttpErrorResponse)) {
    return new ViewerApiError(0, 'network_error', 'The request failed.', undefined);
  }
  const body = err.error as { error?: { code?: ViewerErrorCode; message?: string } } | null;
  const retry = Number.parseInt(err.headers?.get('Retry-After') ?? '', 10);
  return new ViewerApiError(
    err.status,
    body?.error?.code ?? (err.status === 0 ? 'network_error' : `http_${err.status}`),
    body?.error?.message ?? 'The request failed.',
    Number.isFinite(retry) && retry >= 0 ? retry : undefined,
  );
}

/** Queries that run when the page asks, and report a failure at once, also while offline. */
export const once = { retry: false, networkMode: 'always' } as const;

/**
 * Client for /auth/viewer/api. Secrets (passwords, codes) only ever travel in request bodies or come back
 * as redirect targets; nothing is written to browser storage. The CSRF token lives in memory only, and POSTs
 * bypass the mutation cache, which would keep their variables.
 */
@Injectable({ providedIn: 'root' })
export class ViewerApi {
  private readonly queries = inject(QueryClient);
  private readonly http = injectApi();

  /**
   * The central viewer session: CSRF token and the forge identities already signed in. The query cache keeps it
   * until it is refreshed or signing out everywhere ends it.
   */
  session(refresh = false): Promise<ViewerSession> {
    if (refresh) this.forgetSession();
    return this.queries.fetchQuery({
      ...once,
      queryKey: ['session'],
      staleTime: Infinity,
      gcTime: Infinity,
      queryFn: () => this.get(this.http.get('/auth/viewer/api/session')),
    });
  }
  private forgetSession(): void {
    this.queries.removeQueries({ queryKey: ['session'] });
  }

  transaction(tx: string): Promise<ViewerTransaction> {
    return this.get(this.http.get('/auth/viewer/api/transactions/{tx}', { params: { path: { tx } } }));
  }
  complete(tx: string): Promise<ViewerRedirect> {
    return this.post((headers, header) =>
      this.http.post('/auth/viewer/api/transactions/{tx}/complete', {
        params: { path: { tx }, header },
        headers,
        body: {},
      }),
    );
  }
  password(tx: string, password: string): Promise<ViewerRedirect> {
    return this.post((headers, header) =>
      this.http.post('/auth/viewer/api/transactions/{tx}/password', {
        params: { path: { tx }, header },
        headers,
        body: { password },
      }),
    );
  }
  startOAuth(tx: string, switchAccount: boolean): Promise<ViewerOAuthStart> {
    return this.post((headers, header) =>
      this.http.post('/auth/viewer/api/transactions/{tx}/oauth', {
        params: { path: { tx }, header },
        headers,
        body: { switch_account: switchAccount },
      }),
    );
  }
  logoutInfo(ticket: string): Promise<ViewerLogoutInfo> {
    return this.get(this.http.get('/auth/viewer/api/logout/{ticket}', { params: { path: { ticket } } }));
  }
  async logout(scope: ViewerLogoutScope, ticket?: string): Promise<ViewerRedirect> {
    try {
      return await this.post((headers, header) =>
        this.http.post('/auth/viewer/api/logout', { params: { header }, headers, body: { scope, ticket } }),
      );
    } finally {
      // Signing out everywhere clears the central cookie, and with it the CSRF token.
      if (scope === 'all') this.forgetSession();
    }
  }

  private async get<T>(request: Observable<T>): Promise<T> {
    try {
      return await firstValueFrom(request);
    } catch (err) {
      throw toApiError(err);
    }
  }

  /** POSTs with the CSRF header. A rejected token is refreshed once, then the error surfaces. */
  private async post<T>(
    send: (headers: HttpHeaders, header: { 'X-Forge-Pages-CSRF': string }) => Observable<T>,
    retried = false,
  ): Promise<T> {
    const { csrf_token } = await this.session();
    const headers = new HttpHeaders({ 'Content-Type': 'application/json', 'X-Forge-Pages-CSRF': csrf_token });
    try {
      return await firstValueFrom(send(headers, { 'X-Forge-Pages-CSRF': csrf_token }));
    } catch (err) {
      const e = toApiError(err);
      if (e.code === 'csrf_failed' && !retried) {
        await this.session(true);
        return this.post(send, true);
      }
      throw e;
    }
  }
}
