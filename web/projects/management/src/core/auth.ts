import { inject, Injectable, signal } from '@angular/core';
import { Server } from './server';
import { Session } from './session';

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

export function inviteFragment(url: URL) {
  if (url.pathname !== '/login' || !url.hash) return '';
  const code = new URLSearchParams(url.hash.slice(1)).get('invite');
  return code && /^[a-zA-Z0-9_-]{1,64}$/.test(code) ? code : null;
}
function readInvite() {
  const url = new URL(location.href);
  const code = inviteFragment(url);
  if (url.hash) history.replaceState(null, '', url.pathname + url.search);
  return code;
}

// Signing in and out, and linking identities, through a forge.
@Injectable({ providedIn: 'root' })
export class Auth {
  private readonly server = inject(Server);
  private readonly session = inject(Session);
  // The invite code to sign in with; null after a link with an invalid one.
  readonly invite = signal(readInvite());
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
    return this.server.write(
      this.server.api.post('/api/v1/auth/browser', {
        body: { forge, intent: link ? 'link' : 'login', invite, return_to: route },
      }),
      {
        changes: [],
        done: (result) => {
          this.invite.set(''); // kept until now, so a failed start doesn't lose the code
          location.assign(result.authorization_url);
          return false;
        },
      },
    );
  }
  logout() {
    return this.server.write(this.server.api.post('/api/v1/auth/logout'), {
      changes: [],
      done: () => {
        this.session.end(true);
        return false;
      },
    });
  }
}
