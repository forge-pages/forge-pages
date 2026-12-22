import { Component, computed, effect, inject, signal } from '@angular/core';
import { Title } from '@angular/platform-browser';
import { RouterLink, RouterLinkActive, RouterOutlet, NavigationEnd } from '@angular/router';
import { ThemeService } from 'dfx-theme';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideBuilding2,
  lucideCheck,
  lucideChevronsUpDown,
  lucideCircleHelp,
  lucideCopy,
  lucideEye,
  lucideEyeOff,
  lucideFingerprint,
  lucideFolderGit2,
  lucideInfo,
  lucideKeyRound,
  lucideLogOut,
  lucideMailPlus,
  lucideMonitorSmartphone,
  lucidePanelLeft,
  lucidePlus,
  lucideRefreshCw,
  lucideSearch,
  lucideSettings,
  lucideShieldCheck,
  lucideUser,
  lucideUsers,
} from '@ng-icons/lucide';
import { injectIsFetching } from '@tanstack/angular-query';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { HlmAlertDialogImports } from '@spartan-ng/helm/alert-dialog';
import { HlmAvatarImports } from '@spartan-ng/helm/avatar';
import { HlmBreadcrumbImports } from '@spartan-ng/helm/breadcrumb';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmCheckboxImports } from '@spartan-ng/helm/checkbox';
import { HlmCommandImports } from '@spartan-ng/helm/command';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import { HlmInputGroupImports } from '@spartan-ng/helm/input-group';
import { HlmKbdImports } from '@spartan-ng/helm/kbd';
import { HlmLabelImports } from '@spartan-ng/helm/label';
import { HlmSidebarImports, HlmSidebarService } from '@spartan-ng/helm/sidebar';
import { HlmToasterImports } from '@spartan-ng/helm/sonner';
import { HlmTooltipImports } from '@spartan-ng/helm/tooltip';
import { toast } from '@spartan-ng/brain/sonner';
import { Logo } from '@shared/branding/logo';
import { ENDED, State } from './state';
import { Alert, Empty, PageHeader, initials } from './ui';

@Component({
  selector: 'fp-about',
  imports: [NgIcon, HlmInputGroupImports, HlmLabelImports],
  providers: [provideIcons({ lucideCheck, lucideCopy })],
  template: `
    <div class="grid gap-3">
      <h2 class="text-base font-semibold">forge-pages · {{ s.info.data()?.version }}</h2>
      <p class="text-muted-foreground">Host static sites and pull request previews from your Git repositories.</p>
      <label hlmLabel for="login-command">Sign in from the terminal</label>
      <hlm-input-group>
        <input hlmInputGroupInput id="login-command" readonly class="font-mono" [value]="s.command()" />
        <hlm-input-group-addon align="inline-end">
          <button hlmInputGroupButton (click)="s.copy(s.command())">
            <ng-icon [name]="s.copied() === s.command() ? 'lucideCheck' : 'lucideCopy'" aria-hidden="true" />Copy
            command
          </button>
        </hlm-input-group-addon>
      </hlm-input-group>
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
  imports: [Help, HlmCardImports, HlmKbdImports, PageHeader],
  template: `
    <div class="grid gap-5">
      <fp-page-header title="Help"
        ><p description>Shortcuts, guides and how to reach this server from the terminal.</p>
        <p actions class="text-muted-foreground text-xs">
          @if (s.info.data(); as info) {
            Version <span class="text-foreground font-mono break-all">{{ info.version }}</span>
          }
        </p>
      </fp-page-header>
      <section hlmCard>
        <div hlmCardHeader><h2 hlmCardTitle>Keyboard</h2></div>
        <dl hlmCardContent class="grid grid-cols-[max-content_1fr] items-center gap-x-6 gap-y-3 text-xs">
          <dt><kbd hlmKbd>Ctrl K</kbd> or <kbd hlmKbd>⌘ K</kbd></dt>
          <dd>Open quick navigation for pages, projects, namespaces and actions</dd>
          <dt><kbd hlmKbd>Ctrl B</kbd> or <kbd hlmKbd>⌘ B</kbd></dt>
          <dd>Show or hide the navigation</dd>
          <dt><kbd hlmKbd>Esc</kbd></dt>
          <dd>Close a dialog or the navigation sheet</dd>
          <dt><kbd hlmKbd>Tab</kbd></dt>
          <dd>Move between controls. The first stop skips to the main content.</dd>
        </dl>
      </section>
      <section hlmCard>
        <div hlmCardHeader>
          <h2 hlmCardTitle>Guides</h2>
          <p hlmCardDescription>
            Uploads and builds run in CI or the <code>git pages</code> CLI. The dashboard and the terminal UI manage the
            same server.
          </p>
        </div>
        <ul hlmCardContent class="grid list-disc ps-9 text-xs [&_a]:inline-block [&_a]:py-1">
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
      <section hlmCard>
        <div hlmCardContent><fp-about /></div>
      </section>
    </div>
  `,
})
export class HelpPage {
  readonly s = inject(State);
}

@Component({
  imports: [Help, HlmCardImports, PageHeader],
  template: `<div class="grid gap-5">
    <fp-page-header title="About" />
    <section hlmCard>
      <div hlmCardContent><fp-about /></div>
    </section>
  </div>`,
})
export class AboutPage {}

@Component({
  imports: [RouterLink, HlmButton, Empty, PageHeader],
  template: `
    <div class="grid gap-5">
      <fp-page-header title="Page not found" />
      <fp-empty icon="lucideMapPinOff" title="Nothing at this address"
        >This page doesn't exist or is no longer available.
        <a actions hlmBtn routerLink="/projects">Open projects</a>
      </fp-empty>
    </div>
  `,
})
export class NotFound {}

@Component({
  imports: [Logo, HlmButton, HlmInput, Help, HlmCardImports, HlmLabelImports, Alert],
  template: `
    <main class="bg-muted/40 flex min-h-svh items-start justify-center px-4 py-[8vh]">
      <section hlmCard class="w-full max-w-md border-t-[3px] border-t-(--brand-accent)">
        <div hlmCardHeader>
          <div class="flex items-center gap-2 text-base font-semibold tracking-tight">
            <fp-logo class="h-7 w-5" /> forge-pages
          </div>
          <h1 hlmCardTitle class="pt-4 text-2xl">Sign in</h1>
        </div>
        <div hlmCardContent class="grid gap-4">
          @if (s.info.data()?.unclaimed) {
            <fp-alert>This instance is unclaimed. The first person to sign in becomes its administrator.</fp-alert>
          }
          @if (error) {
            <fp-alert tone="error">{{
              error.includes('invite')
                ? 'Invalid, expired or already used invite. Ask an administrator for a new code.'
                : 'Sign-in failed or expired. Try again.'
            }}</fp-alert>
          }
          @if (ended) {
            <fp-alert tone="info" role="status"
              >Your session ended. Sign in again to continue where you left off.</fp-alert
            >
          }
          @if (s.invite() === null) {
            <fp-alert tone="error">Invalid invite. Enter the code by hand.</fp-alert>
          }
          @if (inviting()) {
            <div class="grid gap-2">
              <label hlmLabel for="invite-code">Invite code</label>
              <input
                hlmInput
                id="invite-code"
                type="password"
                autocomplete="off"
                [value]="s.invite() ?? ''"
                (input)="s.invite.set($event.target.value)"
              />
            </div>
          }
          @for (f of s.providers(); track f.host) {
            <button class="w-full" hlmBtn size="lg" [disabled]="s.pending()" (click)="s.login(f.host)">
              Continue with {{ f.host }}
            </button>
          } @empty {
            @if (!s.forges.isPending()) {
              <fp-alert>No login provider available. Ask the operator to configure forge OAuth.</fp-alert>
            }
          }
          @if (!inviting() && !s.info.data()?.unclaimed && s.providers().length) {
            <button hlmBtn variant="link" size="sm" class="justify-self-center" (click)="invited.set(true)">
              I have an invite
            </button>
          }
        </div>
        <div hlmCardFooter class="border-t pt-6"><fp-about class="w-full" /></div>
      </section>
    </main>
  `,
})
export class Login {
  readonly s = inject(State);
  readonly error = new URLSearchParams(location.search).get('error');
  readonly ended = sessionStorage.getItem(ENDED) === '1';
  // Only new accounts need an invite: the field appears for an invite link, a rejected code or on request.
  readonly invited = signal(this.s.invite() !== '' || !!this.error?.includes('invite'));
  readonly inviting = computed(() => this.invited() && !this.s.info.data()?.unclaimed);
  constructor() {
    sessionStorage.removeItem(ENDED);
  }
}

@Component({
  selector: 'fp-root',
  imports: [
    Logo,
    RouterLink,
    RouterLinkActive,
    RouterOutlet,
    HlmButton,
    HlmInput,
    NgIcon,
    HlmAlertDialogImports,
    HlmAvatarImports,
    HlmBreadcrumbImports,
    HlmCheckboxImports,
    HlmCommandImports,
    HlmDialogImports,
    HlmDropdownMenuImports,
    HlmInputGroupImports,
    HlmKbdImports,
    HlmLabelImports,
    HlmSidebarImports,
    HlmToasterImports,
    HlmTooltipImports,
  ],
  providers: [
    provideIcons({
      lucideBuilding2,
      lucideCheck,
      lucideChevronsUpDown,
      lucideCircleHelp,
      lucideCopy,
      lucideEye,
      lucideEyeOff,
      lucideFingerprint,
      lucideFolderGit2,
      lucideInfo,
      lucideKeyRound,
      lucideLogOut,
      lucideMailPlus,
      lucideMonitorSmartphone,
      lucidePanelLeft,
      lucidePlus,
      lucideRefreshCw,
      lucideSearch,
      lucideSettings,
      lucideShieldCheck,
      lucideUser,
      lucideUsers,
    }),
  ],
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
  readonly sidebar = inject(HlmSidebarService);
  readonly title = inject(Title);
  readonly filter = signal('');
  readonly typed = signal('');
  readonly ack = signal(false);
  readonly revealed = signal<number[]>([]);
  readonly path = signal(location.pathname);
  readonly crumbs = computed(() => breadcrumbs(this.path()));
  readonly themes = [
    { value: 'system', label: 'System' },
    { value: 'light', label: 'Light' },
    { value: 'dark', label: 'Dark' },
  ] as const;
  // Label, route and lucide icon; the same icons mark these concepts in empty states.
  readonly nav = computed(() => [
    {
      label: '',
      pages: [
        ['Projects', '/projects', 'lucideFolderGit2'],
        ['Namespaces', '/namespaces', 'lucideBuilding2'],
      ],
    },
    ...(this.s.admin()
      ? [
          {
            label: 'Administration',
            pages: [
              ['Accounts', '/admin/accounts', 'lucideUsers'],
              ['Invites', '/admin/invites', 'lucideMailPlus'],
              ...(this.s.info.data()?.managed_tls ? [['TLS', '/admin/tls', 'lucideShieldCheck']] : []),
            ],
          },
        ]
      : []),
    { label: null, pages: [['Help', '/help', 'lucideCircleHelp']] },
  ]);
  readonly accountPages = [
    ['Profile', '/account', 'lucideUser'],
    ['Identities', '/account/identities', 'lucideFingerprint'],
    ['Sessions', '/account/sessions', 'lucideMonitorSmartphone'],
  ];
  readonly fetching = injectIsFetching();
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
  readonly actions = computed(() => [
    ...this.nav().flatMap((group) => group.pages),
    ['About', '/about', 'lucideInfo'],
    ['Register project', '/projects/register/new', 'lucidePlus'],
    ...this.accountPages,
  ]);
  constructor() {
    this.s.router.events.subscribe((event) => {
      if (event instanceof NavigationEnd) {
        const path = event.urlAfterRedirects.split(/[?#]/)[0];
        const moved = path !== this.path();
        this.path.set(path);
        this.sidebar.setOpenMobile(false);
        this.searching.set(false);
        const labels = this.crumbs().map((c) => c.label);
        this.title.setTitle([...labels.reverse(), 'forge-pages'].join(' · '));
        // Move focus to the new page so screen readers announce it; filters and paging keep focus.
        if (moved && event.id > 1) setTimeout(() => document.getElementById('content')?.focus());
      }
    });
    effect(() => {
      if (this.s.confirmation()) this.typed.set('');
    });
    let shown = false;
    effect(() => {
      if (this.s.secrets().length) {
        this.ack.set(false);
        this.revealed.set([]);
        shown = true;
      } else if (shown) {
        shown = false;
        this.s.restoreFocus();
      }
    });
    // Notices become toasts in Sonner's polite live region; they never carry secrets.
    effect(() => {
      const notice = this.s.notice();
      if (!notice) return;
      toast[notice.tone](notice.text);
      this.s.notice.set(undefined);
    });
  }
  readonly initials = initials;
  // Escape or Cancel closes the confirmation; only answer when it is still waiting.
  confirmState(state: string) {
    if (state === 'closed' && this.s.confirmation()) this.s.answer(false);
  }
  go(url: string) {
    this.searching.set(false);
    void this.s.router.navigateByUrl(url);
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
  }
}
