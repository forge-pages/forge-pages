import { provideTanStackQuery, QueryClient } from '@tanstack/angular-query';
import { provideHttpClient, withFetch, withNoXsrfProtection } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { ViewerApi, ViewerApiError } from './viewer-api';

describe('ViewerApi', () => {
  let api: ViewerApi;
  let http: HttpTestingController;
  const tick = () => new Promise((resolve) => setTimeout(resolve));

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [
        provideTanStackQuery(() => new QueryClient()),
        provideHttpClient(withFetch(), withNoXsrfProtection()),
        provideHttpClientTesting(),
      ],
    });
    api = TestBed.inject(ViewerApi);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('sends the CSRF token as a header and the password only in the body', async () => {
    const result = api.password('tx/1', 'maple-orbit-sunny');
    http.expectOne('/auth/viewer/api/session').flush({ csrf_token: 'c1' });
    await tick();
    const req = http.expectOne('/auth/viewer/api/transactions/tx%2F1/password');
    expect(req.request.method).toBe('POST');
    expect(req.request.headers.get('X-Forge-Pages-CSRF')).toBe('c1');
    // Angular only sends the detected type when no header is set.
    expect(req.request.headers.get('Content-Type') ?? req.request.detectContentTypeHeader()).toBe('application/json');
    expect(req.request.body).toEqual({ password: 'maple-orbit-sunny' });
    expect(req.request.urlWithParams).not.toContain('maple');
    req.flush({ redirect_url: 'https://site/.forge-pages/auth?code=x' });
    await expect(result).resolves.toEqual({ redirect_url: 'https://site/.forge-pages/auth?code=x' });
  });

  it('refreshes a rejected CSRF token once', async () => {
    const result = api.complete('t');
    http.expectOne('/auth/viewer/api/session').flush({ csrf_token: 'old' });
    await tick();
    http
      .expectOne('/auth/viewer/api/transactions/t/complete')
      .flush({ error: { code: 'csrf_failed', message: 'x' } }, { status: 403, statusText: 'Forbidden' });
    await tick();
    http.expectOne('/auth/viewer/api/session').flush({ csrf_token: 'new' });
    await tick();
    const retry = http.expectOne('/auth/viewer/api/transactions/t/complete');
    expect(retry.request.headers.get('X-Forge-Pages-CSRF')).toBe('new');
    retry.flush({ redirect_url: 'https://site/' });
    await expect(result).resolves.toEqual({ redirect_url: 'https://site/' });
  });

  it('maps error bodies and Retry-After', async () => {
    const result = api.password('t', 'wrong');
    http.expectOne('/auth/viewer/api/session').flush({ csrf_token: 'c' });
    await tick();
    http
      .expectOne('/auth/viewer/api/transactions/t/password')
      .flush(
        { error: { code: 'too_many_attempts', message: 'slow down' } },
        { status: 429, statusText: 'Too Many Requests', headers: { 'Retry-After': '42' } },
      );
    const err = (await result.catch((e: unknown) => e)) as ViewerApiError;
    expect(err).toBeInstanceOf(ViewerApiError);
    expect(err.status).toBe(429);
    expect(err.code).toBe('too_many_attempts');
    expect(err.retryAfter).toBe(42);
  });

  it('sends the logout ticket only when there is one and fetches a new session after signing out everywhere', async () => {
    const all = api.logout('all');
    http.expectOne('/auth/viewer/api/session').flush({ csrf_token: 'c' });
    await tick();
    const req = http.expectOne('/auth/viewer/api/logout');
    expect(req.request.body).toEqual({ scope: 'all' });
    req.flush({ redirect_url: '' });
    await all;

    // Signing out everywhere cleared the central cookie, so the old CSRF token is gone.
    const policy = api.logout('policy', 'tk');
    http.expectOne('/auth/viewer/api/session').flush({ csrf_token: 'c2' });
    await tick();
    const req2 = http.expectOne('/auth/viewer/api/logout');
    expect(req2.request.body).toEqual({ ticket: 'tk', scope: 'policy' });
    expect(req2.request.headers.get('X-Forge-Pages-CSRF')).toBe('c2');
    req2.flush({ redirect_url: 'https://site/' });
    await policy;
  });
});
