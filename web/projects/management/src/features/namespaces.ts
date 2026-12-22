import { Owner } from './owner';
import { Component, computed, inject, signal } from '@angular/core';
import { ActivatedRoute, RouterLink, Routes } from '@angular/router';
import { DatePipe } from '@angular/common';
import { toSignal } from '@angular/core/rxjs-interop';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { List, listing } from '../core/list';
import { State, message } from '../core/state';
import { Alert, Empty, Facts, PageHeader, Status } from '../core/ui';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmCollapsibleImports } from '@spartan-ng/helm/collapsible';
import { HlmPaginationImports } from '@spartan-ng/helm/pagination';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideArrowRight,
  lucideChevronRight,
  lucideLogOut,
  lucidePower,
  lucideTrash2,
  lucideUserMinus,
  lucideUserPlus,
} from '@ng-icons/lucide';

// SimUI page header + inline form card + data table.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    Owner,
    List,
    RouterLink,
    HlmButton,
    HlmInput,
    HlmTableImports,
    HlmCardImports,
    HlmFieldImports,
    DatePipe,
    Empty,
    PageHeader,
    Status,
    NgIcon,
  ],
  providers: [provideIcons({ lucideUserPlus })],
  template: `
    <fp-page-header title="Namespaces">
      <p description>Forge owners and groups whose repositories may deploy sites here.</p>
    </fp-page-header>
    <section hlmCard>
      <div hlmCardHeader>
        <h2 hlmCardTitle>Enable or join a namespace</h2>
        <p hlmCardDescription>
          Membership vouches for ownership and grants no project rights. Use an identity with ownership on the forge.
        </p>
      </div>
      <div hlmCardContent>
        <div class="flex flex-wrap items-end gap-3">
          <div hlmField class="max-w-md flex-[1_1_16rem]">
            <label hlmFieldLabel for="namespace-input">Namespace</label>
            <input
              hlmInput
              #ns
              id="namespace-input"
              autocomplete="off"
              spellcheck="false"
              (input)="target.set(ns.value)"
              placeholder="host/owner or host/group/subgroup"
            />
          </div>
          <fp-owner #owner class="flex-[0_1_16rem]" [namespace]="target()" />
          <button hlmBtn (click)="join(ns.value, owner.choice())">
            <ng-icon name="lucideUserPlus" aria-hidden="true" />Enable or join
          </button>
        </div>
      </div>
    </section>
    <fp-list [list]="list" [page]="namespaces.data()" [error]="namespaces.error()">
      @if (namespaces.data()?.items?.length) {
        <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
          <table hlmTable>
            <thead hlmTHead>
              <tr hlmTr>
                <th hlmTh scope="col" class="ps-3">Namespace</th>
                <th hlmTh scope="col">Kind</th>
                <th hlmTh scope="col" class="text-end">Members</th>
                <th hlmTh scope="col">Enabled</th>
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
                  <td hlmTd>{{ n.kind }}</td>
                  <td hlmTd class="text-end tabular-nums">{{ n.member_count }}</td>
                  <td hlmTd class="tabular-nums">
                    <div class="grid">
                      {{ n.enabled_at | date: 'medium' }}
                      <span class="text-muted-foreground">by {{ n.enabled_by_name || 'unknown' }}</span>
                    </div>
                  </td>
                  <td hlmTd class="pe-3">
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
          <a links routerLink="/account/identities">Link an identity</a>
        </fp-empty>
      }
    </fp-list>
  `,
})
class Namespaces {
  readonly target = signal('');
  readonly s = inject(State);
  readonly list = listing('namespace', 'enabled_at');
  readonly namespaces = this.s.query(
    () => ['namespaces', this.list.query()],
    () => this.s.api.get('/api/v1/namespaces', { params: { query: this.list.query() } }),
  );
  async join(namespace: string, identity: string) {
    if (
      await this.s.confirm(
        'Enable or join ' + namespace + '?',
        'Enabling allows repository writers in this namespace to deploy sites.',
      )
    )
      this.s.write(
        this.s.api.post('/api/v1/namespaces', { body: { namespace, identity: identity || undefined } }),
        (v) => void this.s.router.navigateByUrl('/namespaces/' + v.namespace),
      );
  }
}

// Namespace detail (SimUI detail page): header with action, details card, membership and members cards,
// then disable with a collapsible list of affected projects and the danger zone.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    Owner,
    List,
    RouterLink,
    HlmButton,
    HlmTableImports,
    HlmCardImports,
    HlmCollapsibleImports,
    HlmPaginationImports,
    DatePipe,
    Empty,
    PageHeader,
    Facts,
    Status,
    Alert,
    NgIcon,
  ],
  providers: [
    provideIcons({
      lucideUserPlus,
      lucideUserMinus,
      lucideLogOut,
      lucidePower,
      lucideTrash2,
      lucideChevronRight,
      lucideArrowRight,
    }),
  ],
  template: `
    <fp-page-header [title]="name()">
      <a actions hlmBtn variant="outline" routerLink="/projects" [queryParams]="{ namespace: name() }"
        >View projects<ng-icon name="lucideArrowRight" aria-hidden="true"
      /></a>
    </fp-page-header>
    @if (current(); as n) {
      @if (!n.member_count) {
        <fp-alert>Orphaned. A verified owner can join.</fp-alert>
      }
      <section hlmCard>
        <div hlmCardHeader>
          <h2 hlmCardTitle>Details</h2>
        </div>
        <div hlmCardContent>
          <dl fpFacts>
            <dt>Kind</dt>
            <dd>{{ n.kind }}</dd>
            <dt>Enabled</dt>
            <dd>
              {{ n.enabled_at | date: 'medium' }}
              <span class="text-muted-foreground ms-1">by {{ n.enabled_by_name || 'unknown' }}</span>
            </dd>
            <dt>Members</dt>
            <dd>{{ n.member_count }}</dd>
          </dl>
        </div>
      </section>
    } @else if (info.isError()) {
      <fp-alert tone="error" role="alert">Not enabled or unavailable. {{ message(info.error()) }}</fp-alert>
    }
    <section hlmCard>
      <div hlmCardHeader>
        <h2 hlmCardTitle>Your membership</h2>
        <p hlmCardDescription>
          Membership confirms ownership without granting project access. A personal namespace can't be left; disable it
          instead. Removing its member disables it, and a group without members becomes orphaned.
        </p>
      </div>
      <div hlmCardContent>
        <div class="flex flex-wrap items-end gap-3">
          <fp-owner #owner class="flex-[0_1_18rem]" [namespace]="name()" />
          <button hlmBtn (click)="join(owner.choice())">
            <ng-icon name="lucideUserPlus" aria-hidden="true" />Enable or join
          </button>
          @if (own() && current()?.kind !== 'user') {
            <button hlmBtn variant="outline" (click)="leave()">
              <ng-icon name="lucideLogOut" aria-hidden="true" />Leave
            </button>
          }
        </div>
      </div>
    </section>
    <section hlmCard>
      <div hlmCardHeader>
        <h2 hlmCardTitle>Members</h2>
        <p hlmCardDescription>Identities that vouch for this namespace.</p>
      </div>
      <div hlmCardContent>
        <fp-list [list]="list" [page]="members.data()" [error]="members.error()">
          @if (members.data()?.items?.length) {
            <div hlmTableContainer class="ring-foreground/10 ring-1">
              <table hlmTable>
                <thead hlmTHead>
                  <tr hlmTr>
                    <th hlmTh scope="col" class="ps-3">Identity</th>
                    <th hlmTh scope="col">Account</th>
                    <th hlmTh scope="col">Ownership</th>
                    <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
                  </tr>
                </thead>
                <tbody hlmTBody>
                  @for (m of members.data()?.items; track m.identity) {
                    <tr hlmTr>
                      <td hlmTd class="ps-3 font-medium" translate="no">{{ m.identity }}</td>
                      <td hlmTd>
                        {{ m.account_name }} <span class="text-muted-foreground">#{{ m.account_id }}</span>
                      </td>
                      <td hlmTd><fp-status [value]="m.status" [label]="statuses[m.status] ?? m.status" /></td>
                      <td hlmTd class="pe-3 text-end">
                        @if (m.capabilities.remove) {
                          <button hlmBtn variant="outline" size="sm" (click)="leave(m.identity)">
                            <ng-icon name="lucideUserMinus" aria-hidden="true" />Remove member
                          </button>
                        }
                      </td>
                    </tr>
                  }
                </tbody>
              </table>
            </div>
          } @else if (members.isSuccess()) {
            <fp-empty icon="lucideUsers" title="No members"
              >A verified owner can join to vouch for this namespace.</fp-empty
            >
          }
        </fp-list>
      </div>
    </section>
    @if (current()?.capabilities?.delete && impact.data(); as data) {
      <section hlmCard>
        <div hlmCardHeader>
          <h2 hlmCardTitle>Disable namespace</h2>
          <p hlmCardDescription>Block new deployments while keeping existing sites online.</p>
          <div hlmCardAction>
            <button hlmBtn variant="outline" size="sm" (click)="disable(false)">
              <ng-icon name="lucidePower" aria-hidden="true" />Disable
            </button>
          </div>
        </div>
        <div hlmCardContent>
          @if (data.total) {
            <div hlmCollapsible [(expanded)]="affectedOpen" class="border-t pt-3">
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
                <ul class="mt-3 grid grid-cols-[repeat(auto-fill,minmax(11rem,1fr))] gap-x-5 gap-y-1.5 text-xs">
                  @for (row of data.items; track row.name) {
                    <li translate="no">{{ row.name }}</li>
                  }
                </ul>
                @if (data.total > data.page_size) {
                  <div class="mt-3 flex flex-wrap items-center justify-between gap-2">
                    <p class="text-muted-foreground text-xs tabular-nums">
                      {{ 1 + (data.page - 1) * data.page_size }}–{{ min(data.page * data.page_size, data.total) }} of
                      {{ data.total }}
                    </p>
                    <nav hlmPagination aria-label="Affected project pages" class="mx-0 w-auto">
                      <ul hlmPaginationContent>
                        @if (data.page > 1) {
                          <li hlmPaginationItem>
                            <hlm-pagination-previous (click)="page.set(data.page - 1)" />
                          </li>
                        }
                        @if (data.page * data.page_size < data.total) {
                          <li hlmPaginationItem>
                            <hlm-pagination-next (click)="page.set(data.page + 1)" />
                          </li>
                        }
                      </ul>
                    </nav>
                  </div>
                }
              </div>
            </div>
          } @else {
            <p class="text-muted-foreground text-xs">No visible projects are affected.</p>
          }
        </div>
      </section>
      <section hlmCard class="ring-destructive/40">
        <div hlmCardHeader>
          <h2 hlmCardTitle class="text-destructive">Danger zone</h2>
          <p hlmCardDescription>Also remove all affected sites. Some projects may be hidden.</p>
          <div hlmCardAction>
            <button hlmBtn variant="destructive" (click)="disable(true)">
              <ng-icon name="lucideTrash2" aria-hidden="true" />Disable and delete projects
            </button>
          </div>
        </div>
      </section>
    }
  `,
})
class Namespace {
  readonly s = inject(State);
  readonly message = message;
  readonly segments = toSignal(inject(ActivatedRoute).url, { initialValue: [] });
  readonly name = computed(() =>
    this.segments()
      .map((s) => s.path)
      .join('/'),
  );
  readonly list = listing('identity', 'joined_at');
  readonly members = this.s.query(
    () => ['members', this.name(), this.list.query()],
    () =>
      this.s.api.get('/api/v1/memberships', { params: { query: { ...this.list.query(), namespace: this.name() } } }),
  );
  readonly info = this.s.query(
    () => ['namespace', this.name()],
    () => this.s.api.get('/api/v1/namespaces/{ns}', { params: { path: { ns: this.name() } } }),
  );
  readonly affectedOpen = signal(false);
  readonly statuses: Record<string, string> = {
    owner: 'Verified owner',
    not_owner: 'No longer owner',
    unverified: 'Ownership not verified',
  };
  // A failed refetch keeps the previous data; a namespace that was just disabled must not look enabled.
  readonly current = computed(() => (this.info.isError() ? undefined : this.info.data()));
  readonly own = computed(() => this.members.data()?.items.some((m) => m.account_id === this.s.account()?.id));
  readonly page = signal(1);
  readonly min = Math.min;
  readonly impact = this.s.query(
    () => ['namespace-impact', this.name(), this.page()],
    () =>
      this.s.api.get('/api/v1/namespace-impact', { params: { query: { namespace: this.name(), page: this.page() } } }),
    () => !!this.current()?.capabilities?.delete,
  );
  async join(identity: string) {
    if (
      await this.s.confirm(
        'Enable or join ' + this.name() + '?',
        'Enabling grants deployment rights to repository writers.',
      )
    )
      this.s.write(
        this.s.api.post('/api/v1/namespaces', { body: { namespace: this.name(), identity: identity || undefined } }),
      );
  }
  async leave(identity?: string) {
    if (
      await this.s.confirm(
        identity ? 'Remove ' + identity + '?' : 'Leave ' + this.name() + '?',
        'Removing the last member disables a personal namespace or orphans a group.',
      )
    )
      this.s.write(
        this.s.api.delete('/api/v1/memberships/{ns}', { params: { path: { ns: this.name() }, query: { identity } } }),
      );
  }
  async disable(cascade: boolean) {
    if (
      await this.s.confirm(
        cascade ? 'Delete all projects?' : 'Disable namespace?',
        cascade
          ? 'This permanently removes sites, including nested groups. Partial failures require another review.'
          : 'Existing sites keep serving. New deployments stop.',
        cascade ? this.name() : '',
      )
    ) {
      this.s.write(
        this.s.api.delete('/api/v1/namespaces/{ns}', {
          params: { path: { ns: this.name() }, query: { delete_projects: cascade } },
        }),
        (result) => {
          this.s.notice.set('Disabled ' + result.disabled + '. Deleted ' + result.deleted_projects + ' projects.');
          void this.s.router.navigate(['/namespaces']);
        },
      );
    }
  }
}
export const routes: Routes = [
  { path: '', component: Namespaces },
  { path: '**', component: Namespace },
];
