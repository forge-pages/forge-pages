import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';

import { apiError, button, fakeApi, fakeLocation, provideFakes, settle, text } from '../../testing/fakes';
import { routes } from '../app.routes';
import type { ViewerTransaction } from '../viewer/viewer-types';

const privateTx: ViewerTransaction = {
  password_granted: false,
  auto_continue: false,
  host: 'pr-3.docs.pages.example.com',
  mode: 'private',
  forge: { host: 'github.com', type: 'github', name: 'GitHub' },
  login_available: true,
  expires_at: '2026-12-18T23:00:00Z',
};
const passwordTx: ViewerTransaction = {
  password_granted: false,
  auto_continue: false,
  login_available: false,
  host: 'pr-3.docs.pages.example.com',
  mode: 'password',
  expires_at: '',
};

describe('SignIn', () => {
  let api: ReturnType<typeof fakeApi>;
  let location: ReturnType<typeof fakeLocation>;

  async function open(url: string) {
    TestBed.configureTestingModule({ providers: [provideRouter(routes), ...provideFakes(api, location)] });
    const harness = await RouterTestingHarness.create(url);
    await settle(harness.fixture);
    return harness.fixture;
  }

  beforeEach(() => {
    api = fakeApi();
    location = fakeLocation();
  });

  afterEach(() => vi.useRealTimers());

  it('treats a missing transaction as an expired link', async () => {
    const fixture = await open('/');
    expect(text(fixture)).toContain('This sign-in link has expired');
    expect(api.transaction).not.toHaveBeenCalled();
  });

  it('shows the expired page when the forge sign-in lost its transaction', async () => {
    const fixture = await open('/?error=oauth_failed');
    expect(text(fixture)).toContain('This sign-in link has expired');
    expect(api.transaction).not.toHaveBeenCalled();
  });

  it('starts over with the new settings when the access mode changed', async () => {
    api.transaction.mockResolvedValueOnce(passwordTx).mockResolvedValueOnce(privateTx);
    api.password.mockRejectedValue(apiError(409, 'mode_changed'));
    const fixture = await open('/?tx=abc');
    const input = fixture.nativeElement.querySelector('input[type=password]') as HTMLInputElement;
    input.value = 'maple-orbit-sunny';
    input.dispatchEvent(new Event('input'));
    button(fixture, 'Continue').click();
    await settle(fixture);
    expect(api.transaction).toHaveBeenCalledTimes(2);
    expect(text(fixture)).toContain('Sign in to continue');
    expect(text(fixture)).toContain('access settings changed');
    expect(location.replace).not.toHaveBeenCalled();
  });

  it('follows a change to public after a mode change', async () => {
    api.transaction
      .mockResolvedValueOnce(privateTx)
      .mockResolvedValueOnce({ host: 'docs.example.com', mode: 'public', expires_at: '' });
    api.startOAuth.mockRejectedValue(apiError(409, 'mode_changed'));
    api.complete.mockResolvedValue({ redirect_url: 'https://docs.example.com/.forge-pages/auth?code=c' });
    const fixture = await open('/?tx=abc');
    button(fixture, 'Continue with GitHub').click();
    await settle(fixture);
    expect(location.assign).not.toHaveBeenCalled();
    expect(location.replace).toHaveBeenCalledWith('https://docs.example.com/.forge-pages/auth?code=c');
  });

  it('stops after repeated mode changes', async () => {
    api.transaction.mockResolvedValue(passwordTx);
    api.password.mockRejectedValue(apiError(409, 'mode_changed'));
    const fixture = await open('/?tx=abc');
    for (let i = 0; i < 3; i++) {
      const input = fixture.nativeElement.querySelector('input[type=password]') as HTMLInputElement;
      input.value = 'maple-orbit-sunny';
      input.dispatchEvent(new Event('input'));
      button(fixture, 'Continue').click();
      await settle(fixture);
    }
    expect(text(fixture)).toContain('keep changing');
    expect(api.transaction).toHaveBeenCalledTimes(3);
  });

  it('shows the expired page for unknown or foreign transactions', async () => {
    api.transaction.mockRejectedValue(apiError(403, 'transaction_browser_mismatch'));
    const fixture = await open('/?tx=abc');
    expect(api.transaction).toHaveBeenCalledWith('abc');
    expect(text(fixture)).toContain('This sign-in link has expired');
  });

  it('continues automatically with an existing grant and replaces the history entry', async () => {
    api.transaction.mockResolvedValue({ ...privateTx, auto_continue: true });
    api.complete.mockResolvedValue({ redirect_url: 'https://pr-3.docs.pages.example.com/.forge-pages/auth?code=c' });
    const fixture = await open('/?tx=abc');
    expect(api.complete).toHaveBeenCalledWith('abc');
    expect(location.replace).toHaveBeenCalledWith('https://pr-3.docs.pages.example.com/.forge-pages/auth?code=c');
    expect(text(fixture)).toContain('Opening the site');
  });

  it('opens a site that became public while its forge sign-in was cancelled', async () => {
    api.transaction.mockResolvedValue({ ...privateTx, mode: 'public', login_available: false });
    api.complete.mockResolvedValue({ redirect_url: 'https://pr-3.docs.pages.example.com/.forge-pages/auth?code=1' });
    await open('/?tx=abc&error=oauth_denied');
    expect(location.replace).toHaveBeenCalledWith('https://pr-3.docs.pages.example.com/.forge-pages/auth?code=1');
  });

  it('completes immediately when the site became public', async () => {
    api.transaction.mockResolvedValue({ host: 'docs.example.com', mode: 'public', expires_at: '' });
    api.complete.mockResolvedValue({ redirect_url: 'https://docs.example.com/.forge-pages/auth?code=c' });
    await open('/?tx=abc');
    expect(location.replace).toHaveBeenCalled();
  });

  describe('password', () => {
    it('submits the password and leaves for the redirect', async () => {
      api.transaction.mockResolvedValue(passwordTx);
      api.password.mockResolvedValue({ redirect_url: 'https://pr-3/.forge-pages/auth?code=c' });
      const fixture = await open('/?tx=abc');
      expect(text(fixture)).toContain('Enter the password');
      expect(text(fixture)).toContain('pr-3.docs.pages.example.com');
      const input = fixture.nativeElement.querySelector('input[type=password]') as HTMLInputElement;
      expect(document.activeElement?.tagName).toBe('H1');
      input.value = 'maple-orbit-sunny';
      input.dispatchEvent(new Event('input'));
      button(fixture, 'Continue').click();
      await settle(fixture);
      expect(api.password).toHaveBeenCalledWith('abc', 'maple-orbit-sunny');
      expect(location.replace).toHaveBeenCalledWith('https://pr-3/.forge-pages/auth?code=c');
    });

    it('requires a value before calling the server', async () => {
      api.transaction.mockResolvedValue(passwordTx);
      const fixture = await open('/?tx=abc');
      button(fixture, 'Continue').click();
      await settle(fixture);
      expect(api.password).not.toHaveBeenCalled();
      expect(text(fixture)).toContain('Enter the password.');
    });

    it('announces a wrong password and keeps focus in the field', async () => {
      api.transaction.mockResolvedValue(passwordTx);
      api.password.mockRejectedValue(apiError(401, 'invalid_password'));
      const fixture = await open('/?tx=abc');
      const input = fixture.nativeElement.querySelector('input[type=password]') as HTMLInputElement;
      input.value = 'nope-nope-nope';
      input.dispatchEvent(new Event('input'));
      button(fixture, 'Continue').click();
      await settle(fixture);
      const alert = fixture.nativeElement.querySelector('#password-error') as HTMLElement;
      expect(alert.getAttribute('role')).toBe('alert');
      expect(alert.textContent).toContain('not correct');
      expect(input.getAttribute('aria-invalid')).toBe('true');
      expect(input.getAttribute('aria-describedby')).toBe('password-error');
      expect(document.activeElement).toBe(input);
      expect(location.replace).not.toHaveBeenCalled();
    });

    it('sends a rejected password again when asked to, and clears the error when it changes', async () => {
      api.transaction.mockResolvedValue(passwordTx);
      api.password.mockRejectedValueOnce(apiError(401, 'invalid_password'));
      const fixture = await open('/?tx=abc');
      const input = fixture.nativeElement.querySelector('input[type=password]') as HTMLInputElement;
      input.value = 'nope-nope-nope';
      input.dispatchEvent(new Event('input'));
      button(fixture, 'Continue').click();
      await settle(fixture);
      input.value = 'nope-nope-nop';
      input.dispatchEvent(new Event('input'));
      await settle(fixture);
      expect(fixture.nativeElement.querySelector('#password-error')).toBeNull();

      api.password.mockRejectedValueOnce(apiError(401, 'invalid_password'));
      button(fixture, 'Continue').click();
      await settle(fixture);
      expect(text(fixture)).toContain('not correct');
      api.password.mockResolvedValue({ redirect_url: 'https://pr-3/' });
      button(fixture, 'Continue').click();
      await settle(fixture);
      expect(api.password).toHaveBeenCalledTimes(3);
      expect(location.replace).toHaveBeenCalledWith('https://pr-3/');
    });

    it('blocks submission while throttled', async () => {
      vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
      api.transaction.mockResolvedValue(passwordTx);
      api.password.mockRejectedValue(apiError(429, 'too_many_attempts', 30));
      const fixture = await open('/?tx=abc');
      const input = fixture.nativeElement.querySelector('input[type=password]') as HTMLInputElement;
      input.value = 'guess-guess-guess';
      input.dispatchEvent(new Event('input'));
      button(fixture, 'Continue').click();
      await settle(fixture);
      expect(text(fixture)).toContain('Too many attempts');
      expect(text(fixture)).toContain('Wait 30 seconds');
      expect(button(fixture, 'Continue').disabled).toBe(true);

      vi.advanceTimersByTime(31_000);
      await settle(fixture);
      expect(fixture.nativeElement.querySelector('[data-testid=throttled]')).toBeNull();
      expect(button(fixture, 'Continue').disabled).toBe(false);
    });
  });

  describe('private', () => {
    it('starts forge sign-in from an explicit action', async () => {
      api.transaction.mockResolvedValue(privateTx);
      api.startOAuth.mockResolvedValue({ authorize_url: 'https://github.com/login/oauth/authorize?state=s' });
      const fixture = await open('/?tx=abc');
      expect(text(fixture)).toContain('Sign in to continue');
      expect(api.startOAuth).not.toHaveBeenCalled();
      button(fixture, 'Continue with GitHub').click();
      await settle(fixture);
      expect(api.startOAuth).toHaveBeenCalledWith('abc', false);
      expect(location.assign).toHaveBeenCalledWith('https://github.com/login/oauth/authorize?state=s');
    });

    it('offers the signed-in account or another one after a policy logout', async () => {
      api.transaction.mockResolvedValue({
        ...privateTx,
        signed_in_as: { forge: 'github.com', forge_type: 'github', username: 'octocat' },
      });
      api.complete.mockResolvedValue({ redirect_url: 'https://site/x' });
      api.startOAuth.mockResolvedValue({ authorize_url: 'https://github.com/a' });
      const fixture = await open('/?tx=abc');
      expect(api.complete).not.toHaveBeenCalled();
      expect(button(fixture, 'Use another account')).toBeTruthy();
      button(fixture, 'Continue as octocat').click();
      await settle(fixture);
      expect(api.complete).toHaveBeenCalledWith('abc');
      expect(api.startOAuth).not.toHaveBeenCalled();
      expect(location.replace).toHaveBeenCalledWith('https://site/x');
    });

    it('denies without naming the repository and offers account switching', async () => {
      api.transaction.mockResolvedValue({
        ...privateTx,
        auto_continue: true,
        signed_in_as: { forge: 'github.com', forge_type: 'github', username: 'octocat' },
      });
      api.complete.mockRejectedValue(apiError(403, 'access_denied'));
      api.startOAuth.mockResolvedValue({ authorize_url: 'https://github.com/a' });
      const fixture = await open('/?tx=abc');
      expect(text(fixture)).toContain("You can't view this site");
      expect(text(fixture)).toContain('octocat');
      button(fixture, 'Use another account').click();
      await settle(fixture);
      expect(api.startOAuth).toHaveBeenCalledWith('abc', true);
    });

    it('does not retry automatically after a failed forge sign-in', async () => {
      api.transaction.mockResolvedValue({ ...privateTx, auto_continue: true });
      const fixture = await open('/?tx=abc&error=oauth_denied');
      expect(api.complete).not.toHaveBeenCalled();
      expect(text(fixture)).toContain('Sign-in was cancelled');
      expect(text(fixture)).toContain('Continue with GitHub');
    });

    it('asks to sign in again when the forge login expired', async () => {
      api.transaction.mockResolvedValue({ ...privateTx, auto_continue: true });
      api.complete.mockRejectedValue(apiError(401, 'forge_login_expired'));
      const fixture = await open('/?tx=abc');
      expect(text(fixture)).toContain('sign-in has expired');
      expect(text(fixture)).toContain('Continue with GitHub');
    });

    it('explains when the forge has no OAuth app', async () => {
      api.transaction.mockResolvedValue({ ...privateTx, login_available: false });
      const fixture = await open('/?tx=abc');
      expect(text(fixture)).toContain('Sign-in is not available');
    });

    it('retries after a forge outage once Retry-After has passed', async () => {
      vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
      api.transaction.mockResolvedValue({ ...privateTx, auto_continue: true });
      api.complete.mockRejectedValueOnce(apiError(503, 'forge_unavailable', 3));
      api.complete.mockResolvedValueOnce({ redirect_url: 'https://site/' });
      const fixture = await open('/?tx=abc');
      expect(text(fixture)).toContain("Couldn't verify access");
      expect(button(fixture, 'Try again').disabled).toBe(true);
      vi.advanceTimersByTime(4000);
      await settle(fixture);
      button(fixture, 'Try again').click();
      await settle(fixture);
      expect(location.replace).toHaveBeenCalledWith('https://site/');
    });
  });

  it('reports network failures with a retry', async () => {
    api.session.mockRejectedValueOnce(apiError(0, 'network_error'));
    api.transaction.mockResolvedValue(passwordTx);
    const fixture = await open('/?tx=abc');
    expect(text(fixture)).toContain('could not be reached');
    button(fixture, 'Try again').click();
    await settle(fixture);
    expect(text(fixture)).toContain('Enter the password');
  });

  it('never writes to browser storage', async () => {
    const local = vi.spyOn(Storage.prototype, 'setItem');
    api.transaction.mockResolvedValue(passwordTx);
    api.password.mockResolvedValue({ redirect_url: 'https://site/' });
    const fixture = await open('/?tx=abc');
    const input = fixture.nativeElement.querySelector('input[type=password]') as HTMLInputElement;
    input.value = 'maple-orbit-sunny';
    input.dispatchEvent(new Event('input'));
    button(fixture, 'Continue').click();
    await settle(fixture);
    expect(local).not.toHaveBeenCalled();
    expect(document.cookie).toBe('');
  });
});
