import { Component, computed, inject, linkedSignal, signal } from '@angular/core';
import { ActivatedRoute, Router, RouterLink, Routes } from '@angular/router';
import { DatePipe } from '@angular/common';
import { toSignal } from '@angular/core/rxjs-interop';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmCollapsibleImports } from '@spartan-ng/helm/collapsible';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { NgIcon } from '@ng-icons/core';
import { listing, ListImports, Pager, type Paging } from '../core/list';
import { Confirm } from '../core/confirm';
import { current, message, temporary } from '../core/errors';
import { namespaceChanges, Server } from '../core/server';
import { Alert, Empty, Facts, ForgeLink, Loading, PageHeader, Status } from '../core/ui';
import { NamespaceForm } from './namespace-form';

// SimUI page header + data table; enabling and joining open a dialog.
// i(lucideBuilding2)
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    ListImports,
    RouterLink,
    HlmButton,
    HlmTableImports,
    DatePipe,
    Empty,
    NamespaceForm,
    PageHeader,
    Status,
    NgIcon,
  ],
  template: `
    <fp-page-header title="Namespaces">
      <p description>Forge owners and groups whose repositories may deploy sites here.</p>
      <button actions hlmBtn (click)="joining.set(true)">
        <ng-icon name="lucidePlus" aria-hidden="true" />Enable or join
      </button>
    </fp-page-header>
    <fp-list [list]="list" [page]="namespaces.data()" [error]="namespaces.error()" placeholder="Search namespaces…">
      @if (namespaces.data()?.items?.length) {
        <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
          <table hlmTable>
            <thead hlmTHead>
              <tr hlmTr>
                <th hlmTh fpSort="namespace" [list]="list" class="ps-3">Namespace</th>
                <th hlmTh scope="col">Kind</th>
                <th hlmTh scope="col" class="text-end">Members</th>
                <th hlmTh fpSort="enabled_at" [list]="list">Enabled</th>
                <th hlmTh scope="col" class="pe-3">Status</th>
              </tr>
            </thead>
            <tbody hlmTBody>
              @for (n of namespaces.data()?.items; track n.namespace) {
                <tr hlmTr>
                  <td hlmTd class="ps-3">
                    <a class="font-medium" translate="no" [routerLink]="'/namespaces/' + n.namespace">{{
                      n.namespace
                    }}</a>
                  </td>
                  <td hlmTd data-label="Kind">{{ n.kind }}</td>
                  <td hlmTd data-label="Members" class="text-end tabular-nums">
                    {{ n.member_count }}
                    @if (!n.member_count) {
                      <a class="block" [routerLink]="'/namespaces/' + n.namespace">Review membership</a>
                    }
                  </td>
                  <td hlmTd data-label="Enabled" class="tabular-nums">
                    <div class="grid">
                      {{ n.enabled_at | date }}
                      <span class="text-muted-foreground">by {{ n.enabled_by_name || 'unknown' }}</span>
                    </div>
                  </td>
                  <td hlmTd data-label="Status" class="pe-3">
                    <fp-status
                      [value]="n.member_count ? 'enabled' : 'orphaned'"
                      [label]="n.member_count ? 'Enabled' : 'Orphaned'"
                    />
                  </td>
                </tr>
              }
            </tbody>
          </table>
        </div>
      } @else {
        <fp-empty icon="lucideBuilding2" title="No namespaces yet"
          >Enable a namespace you own on the forge so its repositories can deploy sites.
          <button actions hlmBtn (click)="joining.set(true)">
            <ng-icon name="lucidePlus" aria-hidden="true" />Enable or join
          </button>
          <a links routerLink="/account/identities">Link an identity</a>
        </fp-empty>
      }
    </fp-list>
    @if (joining()) {
      <fp-namespace-form (saved)="router.navigateByUrl('/namespaces/' + $event)" (closed)="joining.set(false)" />
    }
  `,
})
class Namespaces {
  readonly router = inject(Router);
  private readonly server = inject(Server);
  readonly joining = signal(false);
  readonly list = listing(['namespace', 'enabled_at']);
  readonly namespaces = this.server.query(
    () => ['namespaces', this.list.query()],
    () => this.server.api.get('/api/v1/namespaces', { params: { query: this.list.query() } }),
  );
}

// Namespace detail (SimUI detail page): header with the membership action, facts, members, then the danger zone
// with a collapsible list of affected projects.
// i(lucideUsers)
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    ListImports,
    Pager,
    RouterLink,
    HlmButton,
    HlmTableImports,
    HlmCardImports,
    HlmCollapsibleImports,
    DatePipe,
    Empty,
    ForgeLink,
    Loading,
    NamespaceForm,
    PageHeader,
    Facts,
    Status,
    Alert,
    NgIcon,
  ],
  template: `
    <fp-page-header [title]="name()">
      <a actions hlmBtn variant="outline" routerLink="/projects" [queryParams]="{ namespace: name() }"
        >View projects<ng-icon name="lucideArrowRight" aria-hidden="true"
      /></a>
      <ng-container actions>
        @if (current(); as n) {
          <fp-forge-link
            button
            [forge]="forge()"
            [url]="n.forge_url"
            [text]="'Open on ' + forge()"
            [label]="'Open on ' + forge() + ': ' + name().slice(forge().length + 1)"
          />
          <!-- A personal namespace only ever has its own identity as a member. -->
          @if (n.member && n.kind !== 'user') {
            <button hlmBtn variant="outline" (click)="leave()">Leave</button>
          }
          @if (!n.member && (n.kind !== 'user' || !n.member_count)) {
            <button hlmBtn (click)="joining.set(true)">Join</button>
          }
        }
      </ng-container>
    </fp-page-header>
    @if (info.error(); as error) {
      <fp-alert tone="error">{{ temporary(error) ? '' : 'Not enabled or unavailable. ' }}{{ message(error) }}</fp-alert>
    }
    @if (current(); as n) {
      @if (!n.member_count) {
        <fp-alert>Nobody vouches for this namespace any more. Someone who owns it on the forge can join.</fp-alert>
      }
      <section hlmCard>
        <div hlmCardContent>
          <dl fpFacts>
            <dt>Kind</dt>
            <dd>{{ n.kind }}</dd>
            <dt>Enabled</dt>
            <dd>
              {{ n.enabled_at | date }}
              <span class="text-muted-foreground ms-1">by {{ n.enabled_by_name || 'unknown' }}</span>
            </dd>
          </dl>
        </div>
      </section>
      <section hlmCard>
        <div hlmCardHeader>
          <h2 hlmCardTitle>Members</h2>
          <p hlmCardDescription>
            @if (n.kind === 'user') {
              A personal namespace has one member. Removing them disables it.
            } @else {
              They vouch for the namespace. Membership grants no project rights.
            }
          </p>
        </div>
        <div hlmCardContent>
          <fp-list
            [list]="list"
            [page]="members.data()"
            [error]="members.error()"
            compact
            placeholder="Search members…"
          >
            @if (members.data()?.items?.length) {
              <div hlmTableContainer class="ring-foreground/10 ring-1">
                <table hlmTable>
                  <thead hlmTHead>
                    <tr hlmTr>
                      <th hlmTh fpSort="identity" [list]="list" class="ps-3">Identity</th>
                      <th hlmTh scope="col">Account</th>
                      <th hlmTh scope="col">Ownership</th>
                      <th hlmTh fpSort="joined_at" [list]="list">Joined</th>
                      <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
                    </tr>
                  </thead>
                  <tbody hlmTBody>
                    @for (m of members.data()?.items; track m.identity) {
                      <tr hlmTr>
                        <td hlmTd class="ps-3 font-medium">
                          <fp-forge-link what="User" [forge]="forge()" [url]="m.forge_url" [text]="m.identity" />
                          @if (m.status === 'not_owner') {
                            <ng-icon class="text-warning" name="lucideTriangleAlert" aria-label="Ownership lost" />
                          }
                        </td>
                        <td hlmTd data-label="Account">
                          {{ m.account_name }} <span class="text-muted-foreground">#{{ m.account_id }}</span>
                        </td>
                        <td hlmTd data-label="Ownership">
                          <fp-status [value]="m.status" [label]="statuses[m.status] ?? m.status" />
                        </td>
                        <td hlmTd data-label="Joined" class="tabular-nums">{{ m.joined_at | date }}</td>
                        <td hlmTd class="pe-3 text-end">
                          @if (m.capabilities.remove) {
                            <button
                              hlmBtn
                              variant="outline"
                              size="sm"
                              [attr.aria-label]="'Remove ' + m.identity"
                              (click)="leave(m.identity)"
                            >
                              Remove
                            </button>
                          }
                        </td>
                      </tr>
                    }
                  </tbody>
                </table>
              </div>
            } @else {
              <fp-empty icon="lucideUsers" title="No members"
                >Someone who owns this namespace on the forge can join.</fp-empty
              >
            }
          </fp-list>
        </div>
      </section>
      @if (n.capabilities.delete) {
        <section hlmCard class="ring-destructive/40">
          <div hlmCardHeader>
            <h2 hlmCardTitle class="text-destructive">Danger zone</h2>
          </div>
          <div hlmCardContent class="grid gap-4">
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div class="grid gap-0.5">
                <h3 class="font-medium">Disable this namespace</h3>
                <p class="text-muted-foreground">Blocks new deployments. Existing sites stay online.</p>
              </div>
              <button hlmBtn variant="outline" (click)="disable(false)">Disable</button>
            </div>
            <div class="flex flex-wrap items-center justify-between gap-3 border-t pt-4">
              <div class="grid gap-0.5">
                <h3 class="font-medium">Disable it and delete its projects</h3>
                <p class="text-muted-foreground">
                  Also removes every project whose repository is in it, with its sites.
                </p>
              </div>
              <button hlmBtn variant="destructive" [disabled]="!affected()" (click)="disable(true)">
                Disable and delete projects
              </button>
            </div>
            @if (impact.error(); as error) {
              <fp-alert tone="error">{{ message(error) }}</fp-alert>
            }
            @if (affected(); as data) {
              @if (data.total) {
                <div hlmCollapsible [(expanded)]="affectedOpen" class="border-t pt-4">
                  <button
                    hlmCollapsibleTrigger
                    class="text-link inline-flex items-center gap-1.5 text-xs font-medium hover:underline"
                  >
                    <ng-icon
                      name="lucideChevronRight"
                      size="16"
                      aria-hidden="true"
                      class="transition-transform motion-reduce:transition-none"
                      [class.rotate-90]="affectedOpen()"
                    />
                    {{ data.total }} affected {{ data.total === 1 ? 'project' : 'projects' }}, including nested groups
                  </button>
                  <div hlmCollapsibleContent>
                    <ul class="my-3 grid grid-cols-[repeat(auto-fill,minmax(11rem,1fr))] gap-x-5 gap-y-1.5">
                      @for (row of data.items; track row.name) {
                        <li>
                          <a translate="no" class="text-link hover:underline" [routerLink]="['/projects', row.name]">{{
                            row.name
                          }}</a>
                        </li>
                      }
                    </ul>
                    <fp-pager local compact label="Affected project pages" [data]="data" (pick)="page.set($event)" />
                  </div>
                </div>
              } @else {
                <p class="text-muted-foreground border-t pt-4">No projects are affected.</p>
              }
            }
          </div>
        </section>
      }
    } @else if (info.isError()) {
      @if (!temporary(info.error())) {
        <button hlmBtn class="justify-self-start" (click)="joining.set(true)">Enable or join</button>
      }
    } @else {
      <fp-loading />
    }
    @if (joining()) {
      <fp-namespace-form
        [namespace]="name()"
        [verb]="current() ? 'Join' : 'Enable or join'"
        (closed)="joining.set(false)"
      />
    }
  `,
})
class Namespace {
  private readonly confirm = inject(Confirm);
  private readonly router = inject(Router);
  private readonly server = inject(Server);
  readonly message = message;
  readonly temporary = temporary;
  readonly segments = toSignal(inject(ActivatedRoute).url, { initialValue: [] });
  readonly name = computed(() =>
    this.segments()
      .map((s) => s.path)
      .join('/'),
  );
  readonly forge = computed(() => this.name().split('/')[0]);
  readonly list = listing(['identity', 'joined_at']);
  readonly joining = linkedSignal({ source: this.name, computation: () => false });
  readonly members = this.server.query(
    () => ['namespace', this.name(), 'members', this.list.query()],
    () =>
      this.server.api.get('/api/v1/memberships', {
        params: { query: { ...this.list.query(), namespace: this.name() } },
      }),
  );
  readonly info = this.server.query(
    () => ['namespace', this.name()],
    () => this.server.api.get('/api/v1/namespaces/{ns}', { params: { path: { ns: this.name() } } }),
  );
  // The route reuses this page for another namespace, which starts afresh.
  readonly affectedOpen = linkedSignal({ source: this.name, computation: () => false });
  readonly statuses: Record<string, string> = {
    owner: 'Verified owner',
    not_owner: 'No longer owner',
    unverified: 'Ownership not verified',
  };
  // A failed refetch keeps the previous data. Show it while the server is unreachable, but a namespace that was
  // just disabled must not look enabled.
  readonly current = computed(() => current(this.info));
  readonly page = linkedSignal<string, Paging>({ source: this.name, computation: () => ({ page: 1 }) });
  readonly impact = this.server.query(
    () => ['namespace', this.name(), 'impact', this.page()],
    () =>
      this.server.api.get('/api/v1/namespace-impact', {
        params: { query: { ...this.page(), namespace: this.name() } },
      }),
    () => !!this.current()?.capabilities.delete,
  );
  readonly affected = computed(() => current(this.impact));
  async leave(identity?: string) {
    const personal = this.current()?.kind === 'user';
    if (
      await this.confirm.ask(
        identity ? 'Remove member' : 'Leave namespace',
        identity ? 'Remove ' + identity + '?' : 'Leave ' + this.name() + '?',
        personal
          ? 'This disables the namespace: existing sites stay online and new deployments stop.'
          : 'Without members a group is orphaned. Its projects keep working until someone disables it.',
      )
    )
      void this.server.write(
        this.server.api.delete('/api/v1/memberships/{ns}', {
          params: { path: { ns: this.name() }, query: { identity } },
        }),
        {
          changes: namespaceChanges,
          done: () => (identity ? 'Removed ' + identity + '.' : 'Left ' + this.name() + '.'),
        },
      );
  }
  async disable(cascade: boolean) {
    if (
      !(await this.confirm.ask(
        cascade ? 'Disable and delete projects' : 'Disable namespace',
        cascade ? 'Disable ' + this.name() + ' and delete its projects?' : 'Disable ' + this.name() + '?',
        cascade
          ? this.affected()?.total +
              ' affected projects. This permanently removes its sites, including nested groups. If some deletions fail, review it again.'
          : 'Existing sites stay online. New deployments stop.',
        { name: cascade ? this.name() : '' },
      ))
    )
      return;
    void this.server.write(
      this.server.api.delete('/api/v1/namespaces/{ns}', {
        params: { path: { ns: this.name() }, query: { delete_projects: cascade } },
      }),
      {
        // Deleted projects take their certificates along.
        changes: cascade ? [...namespaceChanges, ['certificates']] : namespaceChanges,
        done: (result) => {
          void this.router.navigate(['/namespaces']);
          const deleted = result.deleted_projects;
          return (
            'Disabled ' +
            result.disabled +
            '.' +
            (cascade ? ' Deleted ' + deleted + (deleted === 1 ? ' project.' : ' projects.') : '')
          );
        },
      },
    );
  }
}
export const routes: Routes = [
  { path: '', component: Namespaces },
  { path: '**', component: Namespace },
];
