import { Component, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { NavigationEnd, Router } from '@angular/router';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideExternalLink, lucideInfo, lucideKeyRound, lucidePlus, lucideSettings } from '@ng-icons/lucide';
import { HlmCommandImports } from '@spartan-ng/helm/command';
import { HlmLabelImports } from '@spartan-ng/helm/label';
import { Wire } from '@shared/api/client';
import { Confirm } from './confirm';
import { type Destination, Navigation, navigationIcons } from './navigation';
import { Secrets } from './secrets';
import { Server } from './server';
import { Session } from './session';

const words = (text: string) =>
  text
    .toLowerCase()
    .split(/[\s·]+/)
    .filter(Boolean);

// Every typed word has to appear, in any order: "manage tokens docs" finds "Manage tokens · docs".
export function matches(value: string, search: string) {
  return words(search).every((word) => value.toLowerCase().includes(word));
}

// What to ask the server for: the typed text without the name of an action, which no project contains. Like in
// matches(), the action may come before or after the project, and its second word may be unfinished.
export function searchTerm(typed: string) {
  const text = words(typed);
  for (const [verb, object] of [
    ['open', 'repository'],
    ['edit', 'settings'],
    ['manage', 'tokens'],
  ]) {
    const at = text.findIndex((word, i) => word === verb && i + 1 < text.length && object.startsWith(text[i + 1]));
    if (at >= 0) return [...text.slice(0, at), ...text.slice(at + 2)].join(' ');
  }
  return typed.trim();
}

// Quick navigation (Ctrl/⌘ K): pages, projects, namespaces and what can be done with them.
@Component({
  selector: 'fp-palette',
  imports: [HlmCommandImports, HlmLabelImports, NgIcon],
  providers: [
    provideIcons({ ...navigationIcons, lucideExternalLink, lucideInfo, lucideKeyRound, lucidePlus, lucideSettings }),
  ],
  host: { '(window:keydown)': 'shortcut($event)' },
  template: `
    <hlm-command-dialog
      title="Quick navigation"
      description="Find a page, project or namespace"
      [state]="opened() ? 'open' : 'closed'"
      (stateChange)="opened.set($event === 'open')"
    >
      <hlm-command [filter]="matches" (searchChange)="filter.set($event)">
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
                <button
                  hlmCommandItem
                  [value]="'Project · ' + p.name + place(p)"
                  (selected)="go('/projects/' + p.name)"
                >
                  <ng-icon name="lucideFolderGit2" aria-hidden="true" />Project · {{ p.name }}
                </button>
                @if (p.links.repository; as url) {
                  <button hlmCommandItem [value]="'Open repository · ' + p.name + place(p)" (selected)="openForge(url)">
                    <ng-icon name="lucideExternalLink" aria-hidden="true" />Open repository · {{ p.name }}
                  </button>
                }
                @if (p.capabilities.update) {
                  <button
                    hlmCommandItem
                    [value]="'Edit settings · ' + p.name + place(p)"
                    (selected)="go('/projects/' + p.name + '/settings')"
                  >
                    <ng-icon name="lucideSettings" aria-hidden="true" />Edit settings · {{ p.name }}
                  </button>
                }
                @if (p.capabilities.manage_tokens) {
                  <button
                    hlmCommandItem
                    [value]="'Manage tokens · ' + p.name + place(p)"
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
  readonly matches = matches;
  readonly opened = signal(false);
  readonly filter = signal('');
  private readonly query = computed(() => ({ q: searchTerm(this.filter()), page_size: 8 }));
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
  // The server also finds projects by these, so they have to match here too.
  place(p: Wire['Project']) {
    return ' ' + p.forge + '/' + p.repo + ' ' + p.namespace;
  }
  open() {
    this.filter.set('');
    this.opened.set(true);
  }
  go(url: string) {
    this.opened.set(false);
    void this.router.navigateByUrl(url);
  }
  openForge(url: string) {
    this.opened.set(false);
    window.open(url, '_blank', 'noopener,noreferrer');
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
