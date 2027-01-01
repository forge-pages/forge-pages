import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';

import { apiError, button, fakeApi, fakeLocation, provideFakes, settle, text } from '../../testing/fakes';
import { routes } from '../app.routes';

describe('Logout', () => {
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
    api.session.mockResolvedValue({
      csrf_token: 'c',
      identities: [{ forge: 'github.com', forge_type: 'github', username: 'octocat' }],
    });
  });

  it('signs out of one site with its ticket', async () => {
    api.logoutInfo.mockResolvedValue({
      host: 'docs.example.com',
      mode: 'private',
      return_url: 'https://docs.example.com/',
    });
    api.logout.mockResolvedValue({ redirect_url: '' });
    const fixture = await open('/logout?ticket=tk');
    expect(api.logoutInfo).toHaveBeenCalledWith('tk');
    expect(text(fixture)).toContain('docs.example.com');
    expect(text(fixture)).toContain('octocat on github.com');
    button(fixture, 'Sign out of this site').click();
    await settle(fixture);
    expect(api.logout).toHaveBeenCalledWith('policy', 'tk');
    expect(text(fixture)).toContain("You're signed out");
    const back = fixture.nativeElement.querySelector('a') as HTMLAnchorElement;
    expect(back.href).toBe('https://docs.example.com/');
  });

  it('signs out everywhere and follows a redirect', async () => {
    api.logoutInfo.mockResolvedValue({
      host: 'docs.example.com',
      mode: 'password',
      return_url: 'https://docs.example.com/',
    });
    api.logout.mockResolvedValue({ redirect_url: 'https://docs.example.com/' });
    const fixture = await open('/logout?ticket=tk');
    button(fixture, 'Sign out of all sites in this browser').click();
    await settle(fixture);
    expect(api.logout).toHaveBeenCalledWith('all', 'tk');
    expect(location.assign).toHaveBeenCalledWith('https://docs.example.com/');
  });

  it('offers only global logout without a ticket', async () => {
    api.logout.mockResolvedValue({ redirect_url: '' });
    const fixture = await open('/logout');
    expect(api.logoutInfo).not.toHaveBeenCalled();
    expect(text(fixture)).not.toContain('Sign out of this site');
    button(fixture, 'Sign out of all sites in this browser').click();
    await settle(fixture);
    expect(api.logout).toHaveBeenCalledWith('all', undefined);
    expect(text(fixture)).toContain('Every forge-pages viewer session');
  });

  it('does not claim that an unknown ticket signed anyone out', async () => {
    api.logoutInfo.mockRejectedValue(apiError(404, 'logout_ticket_not_found'));
    const fixture = await open('/logout?ticket=gone');
    expect(text(fixture)).toContain('you may still be signed in');
    expect(text(fixture)).not.toContain('Sign out of this site');
    expect(text(fixture)).toContain('Sign out of all sites in this browser');
  });

  it('says so when the ticket expires while the page is open', async () => {
    api.logoutInfo.mockResolvedValue({
      host: 'docs.example.com',
      mode: 'private',
      return_url: 'https://docs.example.com/',
    });
    api.logout.mockRejectedValue(apiError(404, 'logout_ticket_not_found'));
    const fixture = await open('/logout?ticket=tk');
    button(fixture, 'Sign out of this site').click();
    await settle(fixture);
    expect(text(fixture)).not.toContain("You're signed out");
    expect(text(fixture)).toContain('you may still be signed in');
    expect(text(fixture)).toContain('Sign out of all sites in this browser');
  });

  it('shows an error and retries', async () => {
    api.session.mockRejectedValueOnce(apiError(0, 'network_error'));
    const fixture = await open('/logout');
    expect(text(fixture)).toContain("Couldn't sign out");
    button(fixture, 'Try again').click();
    await settle(fixture);
    expect(text(fixture)).toContain('Sign out of all sites in this browser');
  });
});
