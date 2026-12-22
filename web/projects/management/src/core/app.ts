import { Component, computed, effect, inject, signal } from '@angular/core';
import { Title } from '@angular/platform-browser';
import { NavigationEnd, Router, RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { ThemeService } from 'dfx-theme';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideChevronsUpDown, lucideLogOut, lucidePanelLeft, lucideRefreshCw, lucideSearch } from '@ng-icons/lucide';
import { injectIsFetching } from '@tanstack/angular-query';
import { HlmAvatarImports } from '@spartan-ng/helm/avatar';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import { HlmFieldSet } from '@spartan-ng/helm/field';
import { HlmKbdImports } from '@spartan-ng/helm/kbd';
import { HlmSidebarImports, HlmSidebarService } from '@spartan-ng/helm/sidebar';
import { HlmToasterImports } from '@spartan-ng/helm/sonner';
import { HlmTooltipImports } from '@spartan-ng/helm/tooltip';
import { toast } from '@spartan-ng/brain/sonner';
import { Logo } from '@shared/branding/logo';
import { Auth } from './auth';
import { Breadcrumbs, breadcrumbs } from './breadcrumbs';
import { ConfirmDialog } from './confirm';
import { Navigation, navigationIcons } from './navigation';
import { Notices } from './notices';
import { Palette } from './palette';
import { SecretsDialog } from './secrets';
import { Server } from './server';
import { Session } from './session';
import { initials } from './ui';

// The frame around every page: sidebar, header and the dialogs any page can open.
@Component({
  selector: 'fp-root',
  imports: [
    Breadcrumbs,
    ConfirmDialog,
    HlmAvatarImports,
    HlmButton,
    HlmDropdownMenuImports,
    HlmFieldSet,
    HlmKbdImports,
    HlmSidebarImports,
    HlmToasterImports,
    HlmTooltipImports,
    Logo,
    NgIcon,
    Palette,
    RouterLink,
    RouterLinkActive,
    RouterOutlet,
    SecretsDialog,
  ],
  providers: [
    provideIcons({
      ...navigationIcons,
      lucideChevronsUpDown,
      lucideLogOut,
      lucidePanelLeft,
      lucideRefreshCw,
      lucideSearch,
    }),
  ],
  templateUrl: 'app.html',
  host: {
    '(window:focus)': 'refreshSession()',
    '(window:pageshow)': 'resume($event)',
  },
})
export class App {
  private readonly router = inject(Router);
  readonly auth = inject(Auth);
  readonly navigation = inject(Navigation);
  readonly server = inject(Server);
  readonly session = inject(Session);
  readonly sidebar = inject(HlmSidebarService);
  readonly theme = inject(ThemeService);
  readonly fetching = injectIsFetching();
  readonly initials = initials;
  readonly path = signal(location.pathname);
  readonly crumbs = computed(() => breadcrumbs(this.path()));
  readonly themes = [
    { value: 'system', label: 'System' },
    { value: 'light', label: 'Light' },
    { value: 'dark', label: 'Dark' },
  ] as const;
  readonly nav = computed(() => [
    { label: '', pages: this.navigation.main },
    ...(this.session.admin() ? [{ label: 'Administration', pages: this.navigation.admin() }] : []),
    { label: null, pages: this.navigation.help },
  ]);
  constructor() {
    const title = inject(Title);
    const notices = inject(Notices);
    this.router.events.subscribe((event) => {
      if (event instanceof NavigationEnd) {
        const path = event.urlAfterRedirects.split(/[?#]/)[0];
        const moved = path !== this.path();
        this.path.set(path);
        this.sidebar.setOpenMobile(false);
        const labels = this.crumbs().map((c) => c.label);
        title.setTitle([...labels.reverse(), 'forge-pages'].join(' · '));
        // Move focus to the new page so screen readers announce it; filters and paging keep focus.
        if (moved && event.id > 1) setTimeout(() => this.skip());
      }
    });
    // Notices become toasts in Sonner's polite live region, except problems that a form dialog shows.
    effect(() => {
      const notice = notices.latest();
      if (!notice || (notice.tone === 'error' && notices.dialogs)) return;
      toast[notice.tone](notice.text);
      notices.clear();
    });
  }
  go(url: string) {
    void this.router.navigateByUrl(url);
  }
  skip() {
    document.getElementById('content')?.focus();
  }
  refreshSession() {
    if (this.session.account()) void this.session.refresh();
  }
  resume(event: PageTransitionEvent) {
    if (event.persisted) location.reload();
  }
}
