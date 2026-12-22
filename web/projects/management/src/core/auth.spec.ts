import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideTanStackQuery, QueryClient } from '@tanstack/angular-query';
import { Auth, inviteFragment, loginError } from './auth';
import { Notices } from './notices';

describe('Auth', () => {
  it('accepts invite fragments only on login', () => {
    expect(inviteFragment(new URL('https://server/login#invite=abc-_2'))).toBe('abc-_2');
    expect(inviteFragment(new URL('https://server/login#invite=%00'))).toBeNull();
    expect(inviteFragment(new URL('https://server/projects#invite=secret'))).toBe('');
  });
  it('keeps the invite when sign-in could not start', async () => {
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting(), provideTanStackQuery(() => new QueryClient())],
    });
    const auth = TestBed.inject(Auth);
    auth.invite.set('abc');
    const login = auth.login('github.com');
    const request = TestBed.inject(HttpTestingController).expectOne('/api/v1/auth/browser');
    expect(request.request.body.invite).toBe('abc');
    request.flush(null, { status: 503, statusText: 'Unavailable' });
    await login;
    expect(auth.invite()).toBe('abc');
    expect(TestBed.inject(Notices).latest()?.tone).toBe('error');
  });
  it.each([
    ['identity_linked', /already linked to another account/],
    ['access_denied', /./],
    ['something_new', /./],
  ])('explains the sign-in error %s without showing the code', (code, sentence) => {
    expect(loginError(code)).toMatch(sentence);
    expect(loginError(code)).not.toContain(code);
  });
});
