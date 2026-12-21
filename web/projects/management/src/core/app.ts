import { Component, computed, effect, ElementRef, inject, signal, viewChild } from '@angular/core';
import { RouterLink, RouterLinkActive, RouterOutlet, NavigationEnd } from '@angular/router';
import { ThemeService } from 'dfx-theme';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { Logo } from '@shared/branding/logo';
import { State } from './state';

@Component({
  selector: 'fp-about',
  imports: [HlmButton],
  template: `
    <h2>forge-pages · {{ s.info.data()?.version }}</h2>
    <p>Host static sites and pull request previews from your Git repositories.</p>
    <div class="line">
      <code>{{ s.command() }}</code><button hlmBtn variant="outline" (click)="s.copy(s.command())">Copy command</button>
    </div>
  `,
})
export class Help {
  readonly s = inject(State);
}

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
}

@Component({
  selector: 'fp-root',
  imports: [Logo, RouterLink, RouterLinkActive, RouterOutlet, HlmButton, HlmInput],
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
  readonly filter = signal('');
  readonly typed = signal('');
  readonly ack = signal(false);
  readonly revealed = signal<number[]>([]);
  readonly path = signal(location.pathname);
  readonly crumbs = computed(() => this.path().split('/').filter(Boolean));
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
        this.path.set(event.urlAfterRedirects.split('?')[0]);
        this.drawer.set(false);
        this.palette().nativeElement.close();
      }
    });
    effect(() => {
      if (this.s.confirmation()) {
        this.typed.set('');
        this.confirm().nativeElement.showModal();
      } else this.confirm().nativeElement.close();
    });
    effect(() => {
      if (this.s.secrets().length) {
        this.ack.set(false);
        this.revealed.set([]);
        this.secret().nativeElement.showModal();
      } else this.secret().nativeElement.close();
    });
  }
  toggleNavigation() {
    if (this.narrow.matches) this.drawer.update((v) => !v);
    else this.compact.update((v) => !v);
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
    if (e.key === 'Escape') this.drawer.set(false);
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
