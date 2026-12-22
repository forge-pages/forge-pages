import { afterRenderEffect, Component, computed, effect, ElementRef, inject, signal, viewChild } from '@angular/core';
import { Title } from '@angular/platform-browser';
import { RouterLink, RouterLinkActive, RouterOutlet, NavigationEnd } from '@angular/router';
import { ThemeService } from 'dfx-theme';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideMenu } from '@ng-icons/lucide';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { Logo } from '@shared/branding/logo';
import { ENDED, State } from './state';
import { Empty } from './ui';

@Component({
  selector: 'fp-about',
  imports: [HlmButton],
  template: `
    <h2>forge-pages · {{ s.info.data()?.version }}</h2>
    <p>Host static sites and pull request previews from your Git repositories.</p>
    <p class="muted">Sign in from the terminal</p>
    <div class="line command">
      <code>{{ s.command() }}</code><button hlmBtn variant="outline" (click)="s.copy(s.command())">Copy command</button>
    </div>
  `,
})
export class Help {
  readonly s = inject(State);
}

const labels: Record<string, string> = {
  projects: 'Projects',
  namespaces: 'Namespaces',
  account: 'Account',
  admin: 'Administration',
  register: 'Register',
  new: 'New project',
  deployments: 'Deployments',
  previews: 'Previews',
  domains: 'Domains',
  tokens: 'Tokens',
  settings: 'Settings',
  identities: 'Identities',
  sessions: 'Sessions',
  accounts: 'Accounts',
  invites: 'Invites',
  tls: 'TLS',
  help: 'Help',
  about: 'About',
};

// Breadcrumbs name fixed sections and link to every ancestor that is a page of its own.
export function breadcrumbs(path: string) {
  const parts = path.split('/').filter(Boolean);
  return parts.map((part, i) => {
    const url = '/' + parts.slice(0, i + 1).join('/');
    const page =
      i < parts.length - 1 &&
      url !== '/admin' &&
      url !== '/projects/register' &&
      !(parts[0] === 'namespaces' && i === 1);
    const fixed =
      i === 0 || (parts[0] !== 'namespaces' && !(parts[0] === 'projects' && i === 1 && part !== 'register'));
    return { label: (fixed && labels[part]) || decodeURIComponent(part), url: page ? url : null };
  });
}

@Component({
  selector: 'fp-help',
  imports: [Help],
  template: `
    <h1>Help</h1>
    <section>
      <h2>Keyboard</h2>
      <dl class="keys">
        <dt><kbd>Ctrl K</kbd> or <kbd>⌘ K</kbd></dt>
        <dd>Open quick navigation for pages, projects, namespaces and actions</dd>
        <dt><kbd>Esc</kbd></dt>
        <dd>Close a dialog or the navigation drawer</dd>
        <dt><kbd>Tab</kbd></dt>
        <dd>Move between controls. The first stop skips to the main content.</dd>
      </dl>
    </section>
    <section>
      <h2>Guides</h2>
      <p>
        Uploads and builds run in CI or the <code>git pages</code> CLI. The dashboard and the terminal UI manage the
        same server.
      </p>
      <ul>
        <li><a href="https://github.com/forge-pages/forge-pages/blob/main/docs/guides/ci.md">CI setup guide</a></li>
        <li>
          <a href="https://github.com/forge-pages/forge-pages/blob/main/docs/guides/operator.md">Operator guide</a>
        </li>
        <li>
          <a href="https://github.com/forge-pages/forge-pages/blob/main/docs/spec/12-web-management.md"
            >Dashboard reference</a
          >
        </li>
      </ul>
    </section>
    <section><fp-about /></section>
  `,
})
export class HelpPage {}

@Component({
  imports: [Help],
  template: `<h1>About</h1>
    <section><fp-about /></section>`,
})
export class AboutPage {}

@Component({
  imports: [RouterLink, HlmButton, Empty],
  template: `
    <h1>Page not found</h1>
    <fp-empty icon="lucideMapPinOff" title="Nothing at this address"
      >This page doesn't exist or is no longer available.
      <a actions hlmBtn routerLink="/projects">Open projects</a>
    </fp-empty>
  `,
})
export class NotFound {}

@Component({
  imports: [Logo, HlmButton, HlmInput, Help],
  template: `
    <main class="login">
      <section>
        <div class="brand"><fp-logo /> forge-pages</div>
        <h1>Sign in</h1>
        @if (s.info.data()?.unclaimed) {
          <p class="warning">This instance is unclaimed. The first person to sign in becomes its administrator.</p>
        }
        @if (error) {
          <p role="alert">
            {{
              error.includes('invite')
                ? 'Invalid, expired or already used invitation. Request a new code.'
                : 'Sign-in failed or expired. Try again.'
            }}
          </p>
        }
        @if (ended) {
          <p role="status">Your session ended. Sign in again to continue where you left off.</p>
        }
        @if (s.invite() === null) {
          <p role="alert">Invalid invitation. Enter the code manually.</p>
        }
        <label
          >Invitation code (optional)<input
            hlmInput
            type="password"
            autocomplete="off"
            [value]="s.invite() ?? ''"
            (input)="s.invite.set($event.target.value)"
        /></label>
        @for (f of s.providers(); track f.host) {
          <button class="wide" hlmBtn size="lg" [disabled]="s.pending()" (click)="s.login(f.host)">
            Continue with {{ f.host }}
          </button>
        } @empty {
          @if (!s.forges.isPending()) {
            <p>No login provider available. Ask the operator to configure forge OAuth.</p>
          }
        }
        <fp-about />
      </section>
    </main>
  `,
})
export class Login {
  readonly s = inject(State);
  readonly error = new URLSearchParams(location.search).get('error');
  readonly ended = sessionStorage.getItem(ENDED) === '1';
  constructor() {
    sessionStorage.removeItem(ENDED);
  }
}

@Component({
  selector: 'fp-root',
  imports: [Logo, RouterLink, RouterLinkActive, RouterOutlet, HlmButton, HlmInput, NgIcon],
  providers: [provideIcons({ lucideMenu })],
  templateUrl: 'app.html',
  host: {
    '(window:keydown)': 'shortcut($event)',
    '(window:focus)': 'refreshSession()',
    '(window:pageshow)': 'resume($event)',
  },
})
export class App {
  readonly s = inject(State);
  readonly theme = inject(ThemeService);
  readonly drawer = signal(false);
  readonly narrow = matchMedia('(max-width:760px)');
  readonly compact = signal(false);
  readonly palette = viewChild.required<ElementRef<HTMLDialogElement>>('palette');
  readonly confirm = viewChild.required<ElementRef<HTMLDialogElement>>('confirm');
  readonly secret = viewChild.required<ElementRef<HTMLDialogElement>>('secret');
  private shownConfirmation: unknown;
  readonly toggleButton = viewChild<ElementRef<HTMLButtonElement>>('toggle');
  readonly title = inject(Title);
  readonly filter = signal('');
  readonly typed = signal('');
  readonly ack = signal(false);
  readonly revealed = signal<number[]>([]);
  readonly path = signal(location.pathname);
  readonly crumbs = computed(() => breadcrumbs(this.path()));
  readonly pages = computed(() => [
    ['Projects', '/projects'],
    ['Namespaces', '/namespaces'],
    ...(this.s.admin()
      ? [
          ['Accounts', '/admin/accounts'],
          ['Invites', '/admin/invites'],
          ...(this.s.info.data()?.managed_tls ? [['TLS', '/admin/tls']] : []),
        ]
      : []),
    ['Help', '/help'],
    ['About', '/about'],
  ]);
  readonly searching = signal(false);
  readonly projects = this.s.query(
    () => ['switch', this.filter()],
    () => this.s.api.get('/api/v1/projects', { params: { query: { q: this.filter(), page_size: 8 } } }),
    () => this.searching(),
  );
  readonly namespaces = this.s.query(
    () => ['switch-ns', this.filter()],
    () => this.s.api.get('/api/v1/namespaces', { params: { query: { q: this.filter(), page_size: 8 } } }),
    () => this.searching(),
  );
  readonly actions = computed(() =>
    [
      ...this.pages(),
      ['Register project', '/projects/register/new'],
      ['Profile', '/account'],
      ['Identities', '/account/identities'],
      ['Sessions', '/account/sessions'],
    ].filter(([name]) => name.toLowerCase().includes(this.filter().toLowerCase())),
  );
  constructor() {
    this.s.router.events.subscribe((event) => {
      if (event instanceof NavigationEnd) {
        const path = event.urlAfterRedirects.split(/[?#]/)[0];
        const moved = path !== this.path();
        this.path.set(path);
        this.drawer.set(false);
        this.palette().nativeElement.close();
        const labels = this.crumbs().map((c) => c.label);
        this.title.setTitle([...labels.reverse(), 'forge-pages'].join(' · '));
        // Move focus to the new page so screen readers announce it; filters and paging keep focus.
        if (moved && event.id > 1) setTimeout(() => document.getElementById('content')?.focus());
      }
    });
    effect(() => {
      if (this.s.confirmation()) this.typed.set('');
    });
    effect(() => {
      if (this.s.secrets().length) {
        this.ack.set(false);
        this.revealed.set([]);
      }
    });
    // Open dialogs after their content renders so autofocus and the first control receive focus.
    afterRenderEffect(() => {
      const dialog = this.confirm().nativeElement;
      this.shownConfirmation = this.s.confirmation();
      if (this.shownConfirmation) {
        if (!dialog.open) dialog.showModal();
      } else dialog.close();
    });
    let shown = false;
    afterRenderEffect(() => {
      const dialog = this.secret().nativeElement;
      if (this.s.secrets().length) {
        if (!dialog.open) dialog.showModal();
        shown = true;
      } else {
        dialog.close();
        if (shown) this.s.restoreFocus();
        shown = false;
      }
    });
  }
  toggleNavigation() {
    if (this.narrow.matches) this.drawer.update((v) => !v);
    else this.compact.update((v) => !v);
  }
  // A close event can arrive late, after the next confirmation started; only cancel the one that was shown.
  confirmClosed() {
    const c = this.s.confirmation();
    if (c && c === this.shownConfirmation && !this.confirm().nativeElement.open) this.s.answer(false);
  }
  keepSecretOpen() {
    const dialog = this.secret().nativeElement;
    if (this.s.secrets().length && !dialog.open) dialog.showModal();
  }
  skip() {
    document.getElementById('content')?.focus();
  }
  toggle(i: number) {
    this.revealed.update((a) => (a.includes(i) ? a.filter((x) => x !== i) : [...a, i]));
  }
  refreshSession() {
    if (this.s.session()) void this.s.init();
  }
  resume(event: PageTransitionEvent) {
    if (event.persisted) location.reload();
  }
  shortcut(e: KeyboardEvent) {
    if (e.key === 'Escape' && this.drawer()) {
      this.drawer.set(false);
      this.toggleButton()?.nativeElement.focus();
    }
    if (
      (e.metaKey || e.ctrlKey) &&
      e.key.toLowerCase() === 'k' &&
      this.s.session() &&
      !this.s.confirmation() &&
      !this.s.secrets().length
    ) {
      e.preventDefault();
      this.open();
    }
  }
  open() {
    this.filter.set('');
    this.searching.set(true);
    this.palette().nativeElement.showModal();
  }
}
