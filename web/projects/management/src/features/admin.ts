import { Component, computed, inject, input, linkedSignal, output, signal } from '@angular/core';
import { ActivatedRoute, RouterLink, Routes } from '@angular/router';
import { DatePipe } from '@angular/common';
import { FormField, form, required, validate } from '@angular/forms/signals';
import { applyServerErrors, Fields, fieldId } from '../core/forms';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmCheckbox } from '@spartan-ng/helm/checkbox';
import { HlmAvatarImports } from '@spartan-ng/helm/avatar';
import { HlmPaginationImports } from '@spartan-ng/helm/pagination';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideBan,
  lucideEllipsis,
  lucideLogOut,
  lucidePencil,
  lucidePlus,
  lucideRefreshCw,
  lucideShieldMinus,
  lucideShieldPlus,
  lucideTrash2,
  lucideTriangleAlert,
  lucideUserMinus,
} from '@ng-icons/lucide';
import { Wire } from '@shared/api/client';
import { State, message } from '../core/state';
import { List, listing } from '../core/list';
import { Alert, Empty, Facts, PageHeader, Status, initials } from '../core/ui';

// SimUI page header + inline form card + data table.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    HlmButton,
    HlmInput,
    HlmTableImports,
    HlmCardImports,
    HlmFieldImports,
    HlmCheckbox,
    DatePipe,
    List,
    FormField,
    Fields,
    Empty,
    PageHeader,
    Status,
    NgIcon,
  ],
  providers: [provideIcons({ lucidePlus, lucideBan })],
  template: `
    <fp-page-header title="Invites">
      <p description>One-time codes that let a teammate create an account.</p>
    </fp-page-header>
    <section hlmCard>
      <div hlmCardHeader>
        <h2 hlmCardTitle>Create invite</h2>
        <p hlmCardDescription>The code is shown once; share it privately.</p>
      </div>
      <div hlmCardContent>
        <div class="flex flex-wrap items-start gap-x-5 gap-y-3">
          <div hlmField class="max-w-xs flex-[1_1_12rem]">
            <label hlmFieldLabel [for]="ids.expires + '-input'">Expiry duration</label>
            <input
              hlmInput
              autocomplete="off"
              placeholder="7d…"
              [id]="ids.expires + '-input'"
              [formField]="fields.expires"
              [fpInvalid]="fields.expires"
              [fpInvalidId]="ids.expires"
            />
            <fp-error [field]="fields.expires" [id]="ids.expires" />
          </div>
          <div hlmField orientation="horizontal" class="mt-6 w-auto">
            <hlm-checkbox
              inputId="invite-admin"
              [checked]="model().admin"
              (checkedChange)="fields.admin().value.set($event)"
            />
            <label hlmFieldLabel for="invite-admin">Grant administrator access</label>
          </div>
          <button hlmBtn class="mt-5" [disabled]="fields().invalid()" (click)="create()">
            <ng-icon name="lucidePlus" aria-hidden="true" />Create invite
          </button>
        </div>
      </div>
    </section>
    <fp-list [list]="list" [page]="invites.data()" [error]="invites.error()">
      @if (invites.data()?.items?.length) {
        <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
          <table hlmTable>
            <thead hlmTHead>
              <tr hlmTr>
                <th hlmTh scope="col" class="ps-3">Invite</th>
                <th hlmTh scope="col">Role</th>
                <th hlmTh scope="col">Status</th>
                <th hlmTh scope="col">Created by</th>
                <th hlmTh scope="col">Expires</th>
                <th hlmTh scope="col">Redeemed</th>
                <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody hlmTBody>
              @for (i of invites.data()?.items; track i.id) {
                <tr hlmTr>
                  <td hlmTd class="ps-3 font-medium">#{{ i.id }}</td>
                  <td hlmTd><fp-status [value]="i.role" /></td>
                  <td hlmTd><fp-status [value]="i.status" /></td>
                  <td hlmTd>
                    {{ i.created_by_name }} <span class="text-muted-foreground">#{{ i.created_by }}</span>
                  </td>
                  <td hlmTd class="tabular-nums">{{ i.expires_at | date: 'medium' }}</td>
                  <td hlmTd class="tabular-nums">
                    @if (i.redeemed_at) {
                      <div class="grid">
                        {{ i.redeemed_by_name }}
                        <span class="text-muted-foreground">{{ i.redeemed_at | date: 'medium' }}</span>
                      </div>
                    } @else {
                      <span class="text-muted-foreground">Not yet</span>
                    }
                  </td>
                  <td hlmTd class="pe-3 text-end">
                    @if (i.status === 'open') {
                      <button hlmBtn variant="outline" size="sm" (click)="revoke(i.id)">
                        <ng-icon name="lucideBan" aria-hidden="true" />Revoke
                      </button>
                    }
                  </td>
                </tr>
              }
            </tbody>
          </table>
        </div>
      } @else {
        <fp-empty icon="lucideMailPlus" title="No invites yet"
          >Create an invite so a teammate can sign in. Each code works once.</fp-empty
        >
      }
    </fp-list>
  `,
})
class Invites {
  readonly s = inject(State);
  readonly list = listing('created_at', 'id', 'expires_at');
  readonly invites = this.s.query(
    () => ['invites', this.list.query()],
    () => this.s.api.get('/api/v1/invites', { params: { query: this.list.query() } }),
  );
  readonly model = signal({ admin: false, expires: '7d' });
  readonly fields = form(this.model, (p) => required(p.expires, { message: 'Enter a duration such as 7d.' }));
  readonly ids = { expires: fieldId('invite-expires') };
  async create() {
    if (this.model().admin && !(await this.s.confirm('Invite an administrator?', 'This grants full instance access.')))
      return;
    this.s.write(
      this.s.api.post('/api/v1/invites', { body: this.model() }),
      (i) => {
        this.model.set({ admin: false, expires: '7d' });
        if (!i.code) return;
        const entries: [string, string][] = [
          ['Invite code', i.code],
          ['CLI command', this.s.command() + ' --invite ' + i.code],
        ];
        if (i.browser_url) entries.push(['Browser link', i.browser_url]);
        this.s.secrets.set(entries);
      },
      (e) => applyServerErrors(e, { invalid_expiry: this.fields.expires }),
    );
  }
  async revoke(id: number) {
    if (await this.s.confirm('Revoke invite #' + id + '?', 'This code will stop working.'))
      this.s.write(this.s.api.delete('/api/v1/invites/{id}', { params: { path: { id } } }));
  }
}

// Renaming one account inline in its table row; the button follows the field as it is typed.
@Component({
  selector: 'fp-rename',
  imports: [HlmButton, HlmInput, HlmFieldImports, FormField, Fields],
  host: { class: 'grid min-w-56 gap-2' },
  template: `
    <div hlmField>
      <label hlmFieldLabel [for]="id + '-input'">Account name</label>
      <input
        hlmInput
        autocomplete="off"
        spellcheck="false"
        [id]="id + '-input'"
        [formField]="fields.name"
        [fpInvalid]="fields.name"
        [fpInvalidId]="id"
      />
      <fp-error [field]="fields.name" [id]="id" />
    </div>
    <div class="flex gap-2">
      <button hlmBtn size="sm" [disabled]="fields().invalid()" (click)="rename()">Save name</button>
      <button hlmBtn variant="ghost" size="sm" (click)="done.emit()">Cancel</button>
    </div>
  `,
})
class Rename {
  readonly s = inject(State);
  readonly account = input.required<Wire['User']>();
  readonly done = output();
  readonly model = linkedSignal(() => ({ name: this.account().name }));
  readonly fields = form(this.model, (p) =>
    validate(p.name, ({ value }) => (value().trim() ? undefined : { kind: 'required', message: 'Enter a name.' })),
  );
  readonly id = fieldId('account-name');
  rename() {
    this.s.write(
      this.s.api.patch('/api/v1/users/{id}', {
        params: { path: { id: this.account().id } },
        body: { name: this.model().name.trim() },
      }),
      () => {
        this.done.emit();
        void this.s.init();
      },
      (e) => applyServerErrors(e, { invalid_name: this.fields.name }),
    );
  }
}

// SimUI page header + data table with avatars and a row overflow menu.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    List,
    HlmButton,
    HlmTableImports,
    HlmAvatarImports,
    Rename,
    NgIcon,
    HlmDropdownMenuImports,
    HlmPaginationImports,
    PageHeader,
    Status,
    Alert,
  ],
  providers: [
    provideIcons({
      lucideEllipsis,
      lucidePencil,
      lucideShieldPlus,
      lucideShieldMinus,
      lucideLogOut,
      lucideTrash2,
      lucideUserMinus,
    }),
  ],
  template: `
    <fp-page-header title="Accounts">
      <p description>Everyone who can sign in, their linked identities and personal namespaces.</p>
    </fp-page-header>
    <fp-list [list]="list" [page]="accounts.data()" [error]="accounts.error()">
      <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
        <table hlmTable>
          <thead hlmTHead>
            <tr hlmTr>
              <th hlmTh scope="col" class="ps-3">Account</th>
              <th hlmTh scope="col">Role</th>
              <th hlmTh scope="col">Identities</th>
              <th hlmTh scope="col">Personal namespaces</th>
              <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody hlmTBody>
            @for (a of accounts.data()?.items; track a.id) {
              <tr hlmTr>
                <td hlmTd class="ps-3 align-top">
                  @if (editing() === a.id) {
                    <fp-rename [account]="a" (done)="editing.set(0)" />
                  } @else {
                    <div class="flex items-center gap-2.5">
                      <span hlmAvatar class="size-7" aria-hidden="true"
                        ><span hlmAvatarFallback class="text-[10px]">{{ initials(a.name) }}</span></span
                      >
                      <div class="grid">
                        <span class="font-medium">{{ a.name }}</span>
                        <span class="text-muted-foreground">#{{ a.id }}</span>
                      </div>
                    </div>
                  }
                </td>
                <td hlmTd><fp-status [value]="a.role" /></td>
                <td hlmTd>
                  @for (i of a.identities; track i.id) {
                    <span class="block" translate="no">{{ i.forge }}/{{ i.username }}</span>
                  }
                </td>
                <td hlmTd>
                  @for (n of a.personal_namespaces; track n) {
                    <span class="block" translate="no">{{ n }}</span>
                  } @empty {
                    <span class="text-muted-foreground">None</span>
                  }
                </td>
                <td hlmTd class="pe-3">
                  <div class="flex items-center justify-end gap-1.5">
                    @if (editing() !== a.id) {
                      <button hlmBtn variant="outline" size="sm" (click)="editing.set(a.id)">
                        <ng-icon name="lucidePencil" aria-hidden="true" />Rename
                      </button>
                    }
                    @if (!last(a) || a.id !== s.account()?.id) {
                      <button
                        hlmBtn
                        variant="ghost"
                        size="icon-sm"
                        align="end"
                        [hlmDropdownMenuTrigger]="more"
                        [attr.aria-label]="'More actions for ' + a.name"
                      >
                        <ng-icon name="lucideEllipsis" aria-hidden="true" />
                      </button>
                      <ng-template #more>
                        <div hlmDropdownMenu class="min-w-48">
                          @if (!last(a)) {
                            <button hlmDropdownMenuItem (triggered)="role(a)">
                              <ng-icon
                                [name]="a.role === 'admin' ? 'lucideShieldMinus' : 'lucideShieldPlus'"
                                aria-hidden="true"
                              />
                              {{ a.role === 'admin' ? 'Demote to member' : 'Promote to admin' }}
                            </button>
                          }
                          @if (a.id !== s.account()?.id) {
                            <button hlmDropdownMenuItem (triggered)="revoke(a)">
                              <ng-icon name="lucideLogOut" aria-hidden="true" />Revoke all sessions
                            </button>
                            @if (a.capabilities?.delete && !last(a)) {
                              <div hlmDropdownMenuSeparator role="separator"></div>
                              <button
                                hlmDropdownMenuItem
                                variant="destructive"
                                (triggered)="page.set(1); review.set(review() === a.id ? 0 : a.id)"
                              >
                                <ng-icon name="lucideUserMinus" aria-hidden="true" />
                                {{ review() === a.id ? 'Hide removal review' : 'Review removal' }}
                              </button>
                            }
                          }
                        </div>
                      </ng-template>
                    } @else {
                      <!-- Keeps Rename aligned with rows that have a menu. -->
                      <span class="w-7 flex-none" aria-hidden="true"></span>
                    }
                  </div>
                </td>
              </tr>
              @if (review() === a.id) {
                <tr hlmTr data-detail class="bg-muted/50 hover:bg-muted/50">
                  <td hlmTd colspan="5" class="px-3 py-4 whitespace-normal">
                    <div class="grid max-w-2xl gap-3">
                      <h3 class="text-sm font-medium">Removal impact for {{ a.name }}</h3>
                      <p class="text-muted-foreground">
                        Tokens and sessions are revoked. Personal namespaces can be disabled and groups orphaned.
                      </p>
                      @if (impact.error()) {
                        <fp-alert tone="error" role="alert">{{ message(impact.error()) }}</fp-alert>
                      } @else if (impact.data(); as result) {
                        <ul class="grid list-disc gap-1 ps-5">
                          @for (row of result.items; track $index) {
                            <li>
                              {{ row.kind }} · <span translate="no">{{ row.name }}</span> · {{ row.action }}
                            </li>
                          } @empty {
                            <li>No other resources are affected.</li>
                          }
                        </ul>
                        <div class="flex flex-wrap items-center gap-2">
                          @if (result.total > result.page_size) {
                            <nav hlmPagination aria-label="Removal impact pages" class="mx-0 w-auto">
                              <ul hlmPaginationContent>
                                @if (result.page > 1) {
                                  <li hlmPaginationItem>
                                    <hlm-pagination-previous (click)="page.set(result.page - 1)" />
                                  </li>
                                }
                                @if (result.page * result.page_size < result.total) {
                                  <li hlmPaginationItem>
                                    <hlm-pagination-next (click)="page.set(result.page + 1)" />
                                  </li>
                                }
                              </ul>
                            </nav>
                          }
                          <button hlmBtn variant="destructive" size="sm" class="ms-auto" (click)="remove(a)">
                            <ng-icon name="lucideTrash2" aria-hidden="true" />Remove account
                          </button>
                        </div>
                      }
                    </div>
                  </td>
                </tr>
              }
            }
          </tbody>
        </table>
      </div>
    </fp-list>
  `,
})
class Accounts {
  readonly s = inject(State);
  readonly initials = initials;
  readonly editing = signal(0);
  readonly list = listing('name', 'created_at', 'id');
  readonly accounts = this.s.query(
    () => ['users', this.list.query()],
    () => this.s.api.get('/api/v1/users', { params: { query: this.list.query() } }),
  );
  readonly review = signal(0);
  readonly page = signal(1);
  readonly message = message;
  readonly impact = this.s.query(
    () => ['impact', this.review(), this.page()],
    () =>
      this.s.api.get('/api/v1/users/{id}/impact', {
        params: { path: { id: this.review() }, query: { page: this.page() } },
      }),
    () => !!this.review(),
  );
  last(a: Wire['User']) {
    return a.role === 'admin' && this.s.me.data()?.admins === 1;
  }
  async role(a: Wire['User']) {
    const role = a.role === 'admin' ? 'member' : 'admin';
    if (await this.s.confirm('Change role for ' + a.name + ' #' + a.id + '?', 'New role · ' + role))
      this.s.write(this.s.api.patch('/api/v1/users/{id}', { params: { path: { id: a.id } }, body: { role } }), () => {
        if (a.id === this.s.account()?.id) location.replace('/account');
      });
  }
  async revoke(a: Wire['User']) {
    if (await this.s.confirm('Sign out ' + a.name + ' #' + a.id + '?', 'All browser and CLI sessions will end.'))
      this.s.write(this.s.api.delete('/api/v1/users/{id}/sessions', { params: { path: { id: a.id } } }));
  }
  async remove(a: Wire['User']) {
    if (
      await this.s.confirm(
        'Remove ' + a.name + ' #' + a.id + '?',
        'This permanently removes the account and revokes its tokens.',
        a.name,
      )
    )
      this.s.write(this.s.api.delete('/api/v1/users/{id}', { params: { path: { id: a.id } } }), () =>
        this.review.set(0),
      );
  }
}
// SimUI page header + data table, or one certificate as a detail card.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    List,
    RouterLink,
    HlmButton,
    HlmTableImports,
    HlmCardImports,
    DatePipe,
    Empty,
    PageHeader,
    Facts,
    Status,
    Alert,
    NgIcon,
  ],
  providers: [provideIcons({ lucideRefreshCw, lucideTriangleAlert })],
  template: `
    <fp-page-header title="Managed certificates">
      <p description>Certificates this server requests and renews for its hostnames and custom domains.</p>
    </fp-page-header>
    @if (!s.info.data()?.managed_tls) {
      @if (s.info.isSuccess()) {
        <fp-empty icon="lucideShieldCheck" title="Managed certificates are disabled"
          >This server doesn't request certificates itself.</fp-empty
        >
      }
    } @else if (host) {
      @for (t of rows(); track t.hostname) {
        <section hlmCard>
          <div hlmCardHeader>
            <h2 hlmCardTitle class="flex flex-wrap items-center gap-2">
              <span translate="no">{{ t.hostname }}</span><fp-status [value]="t.state" />
            </h2>
            <p hlmCardDescription>{{ kinds[t.kind ?? ''] ?? '' }}</p>
            <div hlmCardAction>
              <button hlmBtn variant="outline" size="sm" (click)="retry(t.hostname)">
                <ng-icon name="lucideRefreshCw" aria-hidden="true" />Retry TLS
              </button>
            </div>
          </div>
          <div hlmCardContent class="grid gap-4">
            <dl fpFacts>
              <dt>Kind</dt>
              <dd>{{ kinds[t.kind ?? ''] ?? '' }}</dd>
              <dt>Project</dt>
              <dd>
                @if (t.project) {
                  <a [routerLink]="['/projects', t.project, 'domains']">{{ t.project }}</a>
                } @else {
                  <span class="text-muted-foreground">None</span>
                }
              </dd>
              <dt>Expires</dt>
              <dd>{{ (t.expires_at | date: 'medium') || 'Unknown' }}</dd>
              <dt>Next attempt</dt>
              <dd>{{ (t.next_attempt | date: 'medium') || 'Unscheduled' }}</dd>
            </dl>
            @if (t.last_error || t.renewal_error) {
              <fp-alert>{{ t.last_error }} {{ t.renewal_error }}</fp-alert>
            }
          </div>
        </section>
      } @empty {
        @if (tls.isSuccess()) {
          <fp-empty icon="lucideShieldCheck" title="No certificate for this hostname"
            >This server doesn't manage a certificate for {{ host }}.</fp-empty
          >
        }
      }
    } @else {
      <fp-list [list]="list" [page]="tls.data()" [error]="tls.error()">
        @if (rows()?.length) {
          <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
            <table hlmTable>
              <thead hlmTHead>
                <tr hlmTr>
                  <th hlmTh scope="col" class="ps-3">Hostname</th>
                  <th hlmTh scope="col">State</th>
                  <th hlmTh scope="col">Project</th>
                  <th hlmTh scope="col">Expires</th>
                  <th hlmTh scope="col">Next attempt</th>
                  <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
                </tr>
              </thead>
              <tbody hlmTBody>
                @for (t of rows(); track t.hostname) {
                  <tr hlmTr>
                    <td hlmTd class="ps-3 whitespace-normal">
                      <div class="grid gap-0.5">
                        <a class="font-medium" translate="no" [routerLink]="['/admin/tls', t.hostname]">{{
                          t.hostname
                        }}</a>
                        <span class="text-muted-foreground">{{ kinds[t.kind ?? ''] ?? '' }}</span>
                        @if (t.last_error || t.renewal_error) {
                          <span class="text-destructive inline-flex items-start gap-1"
                            ><ng-icon
                              name="lucideTriangleAlert"
                              size="14"
                              class="mt-px shrink-0"
                              aria-hidden="true"
                            />{{ t.last_error }} {{ t.renewal_error }}</span
                          >
                        }
                      </div>
                    </td>
                    <td hlmTd><fp-status [value]="t.state" /></td>
                    <td hlmTd>
                      @if (t.project) {
                        <a [routerLink]="['/projects', t.project, 'domains']">{{ t.project }}</a>
                      } @else {
                        <span class="text-muted-foreground">None</span>
                      }
                    </td>
                    <td hlmTd class="tabular-nums">{{ (t.expires_at | date: 'medium') || 'Unknown' }}</td>
                    <td hlmTd class="tabular-nums">{{ (t.next_attempt | date: 'medium') || 'Unscheduled' }}</td>
                    <td hlmTd class="pe-3 text-end">
                      <button hlmBtn variant="outline" size="sm" (click)="retry(t.hostname)">
                        <ng-icon name="lucideRefreshCw" aria-hidden="true" />Retry TLS
                      </button>
                    </td>
                  </tr>
                }
              </tbody>
            </table>
          </div>
        } @else {
          <fp-empty icon="lucideShieldCheck" title="No managed certificates yet"
            >Certificates appear here once the server requests them for its hostnames and custom domains.</fp-empty
          >
        }
      </fp-list>
    }
  `,
})
class TLS {
  readonly s = inject(State);
  readonly list = listing('hostname', 'state', 'kind', 'project');
  readonly kinds: Record<string, string> = {
    server: 'Server certificate (API host, base domain and production sites)',
    previews: 'Preview wildcard',
    domain: 'Custom domain',
  };
  readonly host = inject(ActivatedRoute).snapshot.paramMap.get('host');
  readonly tls = this.s.query(
    () => ['tls', this.host, this.list.query()],
    () =>
      this.s.api.get('/api/v1/tls', {
        params: { query: { ...this.list.query(), q: this.host ?? this.list.query().q } },
      }),
    () => !!this.s.info.data()?.managed_tls,
    (v) => v.items.some((t) => t.state === 'pending' || !!t.next_attempt),
  );
  readonly rows = computed(() => this.tls.data()?.items.filter((t) => !this.host || this.host === t.hostname));
  retry(hostname: string) {
    this.s.write(this.s.api.post('/api/v1/tls/retry', { body: { hostname } }));
  }
}
export const routes: Routes = [
  { path: 'accounts', component: Accounts },
  { path: 'invites', component: Invites },
  { path: 'tls', component: TLS },
  { path: 'tls/:host', component: TLS },
];
