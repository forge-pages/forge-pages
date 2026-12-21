import { HttpClient, HttpErrorResponse, HttpHeaders } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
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

/** The viewer endpoints, owned by the Go server. Relative to the document base (/auth/viewer/). */
const API = 'api';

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
  const body = err.error as { error?: { code?: string; message?: string } } | null;
  const retry = Number.parseInt(err.headers?.get('Retry-After') ?? '', 10);
  return new ViewerApiError(
    err.status,
    body?.error?.code ?? (err.status === 0 ? 'network_error' : `http_${err.status}`),
    body?.error?.message ?? 'The request failed.',
    Number.isFinite(retry) && retry >= 0 ? retry : undefined,
  );
}

/**
 * Client for /auth/viewer/api. Secrets (passwords, codes) only ever travel in request bodies or come back
 * as redirect targets; nothing is written to browser storage. The CSRF token lives in memory only.
 */
@Injectable({ providedIn: 'root' })
export class ViewerApi {
  private readonly http = inject(HttpClient);
  private csrf: Promise<ViewerSession> | undefined;

  /** The central viewer session: CSRF token and the forge identities already signed in. */
  session(refresh = false): Promise<ViewerSession> {
    if (refresh || !this.csrf) {
      const p = this.get<ViewerSession>(`${API}/session`);
      p.catch(() => {
        if (this.csrf === p) this.csrf = undefined;
      });
      this.csrf = p;
    }
    return this.csrf;
  }

  transaction(tx: string): Promise<ViewerTransaction> {
    return this.get<ViewerTransaction>(`${API}/transactions/${encodeURIComponent(tx)}`);
  }

  complete(tx: string): Promise<ViewerRedirect> {
    return this.post<ViewerRedirect>(`${API}/transactions/${encodeURIComponent(tx)}/complete`, {});
  }

  password(tx: string, password: string): Promise<ViewerRedirect> {
    return this.post<ViewerRedirect>(`${API}/transactions/${encodeURIComponent(tx)}/password`, { password });
  }

  startOAuth(tx: string, switchAccount: boolean): Promise<ViewerOAuthStart> {
    return this.post<ViewerOAuthStart>(`${API}/transactions/${encodeURIComponent(tx)}/oauth`, {
      switch_account: switchAccount,
    });
  }

  logoutInfo(ticket: string): Promise<ViewerLogoutInfo> {
    return this.get<ViewerLogoutInfo>(`${API}/logout/${encodeURIComponent(ticket)}`);
  }

  async logout(scope: ViewerLogoutScope, ticket?: string): Promise<ViewerRedirect> {
    try {
      return await this.post<ViewerRedirect>(`${API}/logout`, ticket ? { ticket, scope } : { scope });
    } finally {
      // Signing out everywhere clears the central cookie, and with it the CSRF token.
      if (scope === 'all') this.csrf = undefined;
    }
  }

  private async get<T>(url: string): Promise<T> {
    try {
      return await firstValueFrom(this.http.get<T>(url));
    } catch (err) {
      throw toApiError(err);
    }
  }

  /** POSTs with the CSRF header. A rejected token is refreshed once, then the error surfaces. */
  private async post<T>(url: string, body: object, retried = false): Promise<T> {
    const { csrf_token } = await this.session();
    const headers = new HttpHeaders({ 'Content-Type': 'application/json', 'X-Forge-Pages-CSRF': csrf_token });
    try {
      return await firstValueFrom(this.http.post<T>(url, body, { headers }));
    } catch (err) {
      const e = toApiError(err);
      if (e.code === 'csrf_failed' && !retried) {
        await this.session(true);
        return this.post<T>(url, body, true);
      }
      throw e;
    }
  }
}
