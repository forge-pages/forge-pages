import { Component, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { NavigationEnd, Router } from '@angular/router';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideInfo, lucideKeyRound, lucidePlus, lucideSettings } from '@ng-icons/lucide';
import { HlmCommandImports } from '@spartan-ng/helm/command';
import { HlmLabelImports } from '@spartan-ng/helm/label';
import { Confirm } from './confirm';
import { type Destination, Navigation, navigationIcons } from './navigation';
import { Secrets } from './secrets';
import { Server } from './server';
import { Session } from './session';

// Quick navigation (Ctrl/⌘ K): pages, projects, namespaces and what can be done with them.
@Component({
  selector: 'fp-palette',
  imports: [HlmCommandImports, HlmLabelImports, NgIcon],
  providers: [provideIcons({ ...navigationIcons, lucideInfo, lucideKeyRound, lucidePlus, lucideSettings })],
  host: { '(window:keydown)': 'shortcut($event)' },
  template: `
    <hlm-command-dialog
      title="Quick navigation"
      description="Find a page, project or namespace"
      [state]="opened() ? 'open' : 'closed'"
      (stateChange)="opened.set($event === 'open')"
    >
      <hlm-command (searchChange)="filter.set($event)">
        <label hlmLabel class="sr-only" for="palette-search">Search destinations</label>
        <hlm-command-input inputId="palette-search" placeholder="Find a page, project or namespace" />
        <hlm-command-list>
          <div *hlmCommandEmptyState hlmCommandEmpty>No results</div>
          <hlm-command-group>
            <hlm-command-group-label>Pages</hlm-command-group-label>
            @for (item of pages(); track item.url) {
              <button hlmCommandItem [value]="item.label" (selected)="go(item.url)">
                <ng-icon [name]="item.icon" aria-hidden="true" />{{ item.label }}
              </button>
            }
          </hlm-command-group>
          @if (projects.data()?.items?.length) {
            <hlm-command-group>
              <hlm-command-group-label>Projects</hlm-command-group-label>
              @for (p of projects.data()?.items; track p.name) {
                <button hlmCommandItem [value]="'Project · ' + p.name" (selected)="go('/projects/' + p.name)">
                  <ng-icon name="lucideFolderGit2" aria-hidden="true" />Project · {{ p.name }}
                </button>
                @if (p.capabilities?.update) {
                  <button
                    hlmCommandItem
                    [value]="'Edit settings · ' + p.name"
                    (selected)="go('/projects/' + p.name + '/settings')"
                  >
                    <ng-icon name="lucideSettings" aria-hidden="true" />Edit settings · {{ p.name }}
                  </button>
                }
                @if (p.capabilities?.manage_tokens) {
                  <button
                    hlmCommandItem
                    [value]="'Manage tokens · ' + p.name"
                    (selected)="go('/projects/' + p.name + '/tokens')"
                  >
                    <ng-icon name="lucideKeyRound" aria-hidden="true" />Manage tokens · {{ p.name }}
                  </button>
                }
              }
            </hlm-command-group>
          }
          @if (namespaces.data()?.items?.length) {
            <hlm-command-group>
              <hlm-command-group-label>Namespaces</hlm-command-group-label>
              @for (n of namespaces.data()?.items; track n.namespace) {
                <button
                  hlmCommandItem
                  [value]="'Namespace · ' + n.namespace"
                  (selected)="go('/namespaces/' + n.namespace)"
                >
                  <ng-icon name="lucideBuilding2" aria-hidden="true" />Namespace · {{ n.namespace }}
                </button>
              }
            </hlm-command-group>
          }
        </hlm-command-list>
      </hlm-command>
    </hlm-command-dialog>
  `,
})
export class Palette {
  private readonly router = inject(Router);
  private readonly session = inject(Session);
  private readonly confirm = inject(Confirm);
  private readonly secrets = inject(Secrets);
  private readonly navigation = inject(Navigation);
  private readonly server = inject(Server);
  readonly opened = signal(false);
  readonly filter = signal('');
  private readonly query = computed(() => ({ q: this.filter(), page_size: 8 }));
  readonly projects = this.server.query(
    () => ['projects', 'palette', this.query()],
    () => this.server.api.get('/api/v1/projects', { params: { query: this.query() } }),
    () => this.opened(),
  );
  readonly namespaces = this.server.query(
    () => ['namespaces', 'palette', this.query()],
    () => this.server.api.get('/api/v1/namespaces', { params: { query: this.query() } }),
    () => this.opened(),
  );
  readonly pages = computed<Destination[]>(() => [
    ...this.navigation.main,
    ...this.navigation.admin(),
    ...this.navigation.help,
    { label: 'About', url: '/about', icon: 'lucideInfo' },
    { label: 'Register project', url: '/projects/register/new', icon: 'lucidePlus' },
    ...this.navigation.account,
  ]);
  constructor() {
    this.router.events.pipe(takeUntilDestroyed()).subscribe((event) => {
      if (event instanceof NavigationEnd) this.opened.set(false);
    });
  }
  open() {
    this.filter.set('');
    this.opened.set(true);
  }
  go(url: string) {
    this.opened.set(false);
    void this.router.navigateByUrl(url);
  }
  // Not on Login, and not over a question or credentials that wait for an answer.
  shortcut(e: KeyboardEvent) {
    if (
      (e.metaKey || e.ctrlKey) &&
      e.key.toLowerCase() === 'k' &&
      this.session.account() &&
      !this.confirm.question() &&
      !this.secrets.shown().length
    ) {
      e.preventDefault();
      this.open();
    }
  }
}
