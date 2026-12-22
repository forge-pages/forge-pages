import { Component, computed, inject, input, linkedSignal, output, signal } from '@angular/core';
import { ActivatedRoute, RouterLink, Routes } from '@angular/router';
import { DatePipe } from '@angular/common';
import { FormField, form, required, validate } from '@angular/forms/signals';
import { applyServerErrors, Fields, fieldId } from '../core/forms';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import { provideSpartanHlm } from '@spartan-ng/helm/utils';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideEllipsis } from '@ng-icons/lucide';
import { Wire } from '@shared/api/client';
import { State, message } from '../core/state';
import { List, listing } from '../core/list';
import { Empty, tone } from '../core/ui';

@Component({
  imports: [HlmButton, HlmInput, DatePipe, List, FormField, Fields, Empty],
  template: `
    <h1>Invites</h1>
    <section>
      <div class="card-head"><h2>Create invite</h2></div>
      <div class="form-row">
        <label
          >Expiry duration<input
            hlmInput
            autocomplete="off"
            placeholder="7d…"
            [formField]="fields.expires"
            [fpInvalid]="fields.expires"
            [fpInvalidId]="ids.expires" /><fp-error [field]="fields.expires" [id]="ids.expires"
        /></label>
        <label class="line"><input type="checkbox" [formField]="fields.admin" />Grant administrator access</label>
        <button hlmBtn [disabled]="fields().invalid()" (click)="create()">Create invite</button>
      </div>
    </section>
    <fp-list [list]="list" [page]="invites.data()" [error]="invites.error()">
      @if (invites.data()?.items?.length) {
        <table class="table">
          <thead>
            <tr>
              <th scope="col">Invite</th>
              <th scope="col">Role</th>
              <th scope="col">Status</th>
              <th scope="col">Created by</th>
              <th scope="col">Expires</th>
              <th scope="col">Redeemed</th>
              <th scope="col" class="actions"><span class="sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody>
            @for (i of invites.data()?.items; track i.id) {
              <tr>
                <td data-label="Invite">#{{ i.id }}</td>
                <td data-label="Role">
                  <span class="badge">{{ i.role }}</span>
                </td>
                <td data-label="Status">
                  <span [class]="tone(i.status)">{{ i.status }}</span>
                </td>
                <td data-label="Created by">
                  {{ i.created_by_name }} <span class="muted">#{{ i.created_by }}</span>
                </td>
                <td data-label="Expires" class="date">{{ i.expires_at | date: 'medium' }}</td>
                <td data-label="Redeemed" class="date">
                  @if (i.redeemed_at) {
                    {{ i.redeemed_by_name }}<small>{{ i.redeemed_at | date: 'medium' }}</small>
                  } @else {
                    <span class="muted">Not yet</span>
                  }
                </td>
                <td class="actions">
                  @if (i.status === 'open') {
                    <button hlmBtn variant="outline" size="sm" (click)="revoke(i.id)">Revoke</button>
                  }
                </td>
              </tr>
            }
          </tbody>
        </table>
      } @else {
        <fp-empty icon="lucideMail" title="No invites yet"
          >Create an invite so a teammate can sign in. Each code works once.</fp-empty
        >
      }
    </fp-list>
  `,
})
class Invites {
  readonly s = inject(State);
  readonly tone = tone;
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
  imports: [HlmButton, HlmInput, FormField, Fields],
  host: { style: 'display: block' },
  template: `
    <label
      >Account name<input
        hlmInput
        autocomplete="off"
        spellcheck="false"
        [formField]="fields.name"
        [fpInvalid]="fields.name"
        [fpInvalidId]="id" /><fp-error [field]="fields.name" [id]="id"
    /></label>
    <div class="line">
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

@Component({
  imports: [List, HlmButton, Rename, NgIcon, HlmDropdownMenuImports],
  providers: [provideIcons({ lucideEllipsis })],
  template: `
    <h1>Accounts</h1>
    <fp-list [list]="list" [page]="accounts.data()" [error]="accounts.error()">
      <table class="table">
        <thead>
          <tr>
            <th scope="col">Account</th>
            <th scope="col">Role</th>
            <th scope="col">Identities</th>
            <th scope="col">Personal namespaces</th>
            <th scope="col" class="actions"><span class="sr-only">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          @for (a of accounts.data()?.items; track a.id) {
            <tr>
              <td data-label="Account">
                @if (editing() === a.id) {
                  <fp-rename [account]="a" (done)="editing.set(0)" />
                } @else {
                  <strong>{{ a.name }}</strong><small>#{{ a.id }}</small>
                }
              </td>
              <td data-label="Role">
                <span class="badge">{{ a.role }}</span>
              </td>
              <td data-label="Identities">
                @for (i of a.identities; track i.id) {
                  <span class="block" translate="no">{{ i.forge }}/{{ i.username }}</span>
                }
              </td>
              <td data-label="Namespaces">
                @for (n of a.personal_namespaces; track n) {
                  <span class="block" translate="no">{{ n }}</span>
                } @empty {
                  <span class="muted">None</span>
                }
              </td>
              <td class="actions">
                <div class="line">
                  @if (editing() !== a.id) {
                    <button hlmBtn variant="outline" size="sm" (click)="editing.set(a.id)">Rename</button>
                  }
                  @if (!last(a) || a.id !== s.account()?.id) {
                    <button
                      hlmBtn
                      variant="ghost"
                      size="icon-sm"
                      [hlmDropdownMenuTrigger]="more"
                      [align]="menuAlign"
                      [attr.aria-label]="'More actions for ' + a.name"
                    >
                      <ng-icon name="lucideEllipsis" aria-hidden="true" />
                    </button>
                    <ng-template #more>
                      <div hlmDropdownMenu class="row-menu">
                        @if (!last(a)) {
                          <button hlmDropdownMenuItem (triggered)="role(a)">
                            {{ a.role === 'admin' ? 'Demote to member' : 'Promote to admin' }}
                          </button>
                        }
                        @if (a.id !== s.account()?.id) {
                          <button hlmDropdownMenuItem (triggered)="revoke(a)">Revoke all sessions</button>
                          @if (a.capabilities?.delete && !last(a)) {
                            <div hlmDropdownMenuSeparator role="separator"></div>
                            <button
                              hlmDropdownMenuItem
                              variant="destructive"
                              (triggered)="page.set(1); review.set(review() === a.id ? 0 : a.id)"
                            >
                              {{ review() === a.id ? 'Hide removal review' : 'Review removal' }}
                            </button>
                          }
                        }
                      </div>
                    </ng-template>
                  } @else {
                    <!-- Keeps Rename aligned with rows that have a menu. -->
                    <span class="menu-spacer" aria-hidden="true"></span>
                  }
                </div>
              </td>
            </tr>
            @if (review() === a.id) {
              <tr class="detail">
                <td colspan="5">
                  <h3>Removal impact for {{ a.name }}</h3>
                  <p class="muted">
                    Tokens and sessions are revoked. Personal namespaces can be disabled and groups orphaned.
                  </p>
                  @if (impact.error()) {
                    <p role="alert">{{ message(impact.error()) }}</p>
                  } @else if (impact.data(); as result) {
                    <ul>
                      @for (row of result.items; track $index) {
                        <li>
                          {{ row.kind }} · <span translate="no">{{ row.name }}</span> · {{ row.action }}
                        </li>
                      } @empty {
                        <li>No other resources are affected.</li>
                      }
                    </ul>
                    <div class="line">
                      @if (result.total > result.page_size) {
                        <button
                          hlmBtn
                          variant="outline"
                          size="sm"
                          [disabled]="result.page <= 1"
                          (click)="page.set(result.page - 1)"
                        >
                          Previous
                        </button>
                        <button
                          hlmBtn
                          variant="outline"
                          size="sm"
                          [disabled]="result.page * result.page_size >= result.total"
                          (click)="page.set(result.page + 1)"
                        >
                          Next
                        </button>
                      }
                      <button hlmBtn variant="destructive" size="sm" class="push" (click)="remove(a)">
                        Remove account
                      </button>
                    </div>
                  }
                </td>
              </tr>
            }
          }
        </tbody>
      </table>
    </fp-list>
  `,
})
class Accounts {
  readonly s = inject(State);
  // The menu opens toward the content: actions sit at the row's end on wide screens and its start on narrow ones.
  readonly menuAlign = matchMedia('(max-width:760px)').matches ? ('start' as const) : ('end' as const);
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
@Component({
  imports: [List, RouterLink, HlmButton, DatePipe, Empty],
  template: `
    <h1>Managed certificates</h1>
    @if (!s.info.data()?.managed_tls) {
      @if (s.info.isSuccess()) {
        <fp-empty icon="lucideShieldCheck" title="Managed certificates are disabled"
          >This server doesn't request certificates itself.</fp-empty
        >
      }
    } @else if (host) {
      @for (t of rows(); track t.hostname) {
        <section>
          <div class="card-head">
            <h2 translate="no">{{ t.hostname }}</h2>
            <span [class]="tone(t.state)">{{ t.state }}</span>
            <div class="head-actions">
              <button hlmBtn variant="outline" size="sm" (click)="retry(t.hostname)">Retry TLS</button>
            </div>
          </div>
          <dl class="facts">
            <dt>Kind</dt>
            <dd>{{ kinds[t.kind ?? ''] ?? '' }}</dd>
            <dt>Project</dt>
            <dd>
              @if (t.project) {
                <a [routerLink]="['/projects', t.project, 'domains']">{{ t.project }}</a>
              } @else {
                <span class="muted">None</span>
              }
            </dd>
            <dt>Expires</dt>
            <dd>{{ (t.expires_at | date: 'medium') || 'Unknown' }}</dd>
            <dt>Next attempt</dt>
            <dd>{{ (t.next_attempt | date: 'medium') || 'Unscheduled' }}</dd>
          </dl>
          @if (t.last_error || t.renewal_error) {
            <p class="warning">⚠ {{ t.last_error }} {{ t.renewal_error }}</p>
          }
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
          <table class="table">
            <thead>
              <tr>
                <th scope="col">Hostname</th>
                <th scope="col">State</th>
                <th scope="col">Project</th>
                <th scope="col">Expires</th>
                <th scope="col">Next attempt</th>
                <th scope="col" class="actions"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody>
              @for (t of rows(); track t.hostname) {
                <tr>
                  <td data-label="Hostname">
                    <a translate="no" [routerLink]="['/admin/tls', t.hostname]">{{ t.hostname }}</a>
                    <small>{{ kinds[t.kind ?? ''] ?? '' }}</small>
                    @if (t.last_error || t.renewal_error) {
                      <small class="error-text">⚠ {{ t.last_error }} {{ t.renewal_error }}</small>
                    }
                  </td>
                  <td data-label="State">
                    <span [class]="tone(t.state)">{{ t.state }}</span>
                  </td>
                  <td data-label="Project">
                    @if (t.project) {
                      <a [routerLink]="['/projects', t.project, 'domains']">{{ t.project }}</a>
                    } @else {
                      <span class="muted">None</span>
                    }
                  </td>
                  <td data-label="Expires" class="date">{{ (t.expires_at | date: 'medium') || 'Unknown' }}</td>
                  <td data-label="Next attempt" class="date">
                    {{ (t.next_attempt | date: 'medium') || 'Unscheduled' }}
                  </td>
                  <td class="actions">
                    <button hlmBtn variant="outline" size="sm" (click)="retry(t.hostname)">Retry TLS</button>
                  </td>
                </tr>
              }
            </tbody>
          </table>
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
  readonly tone = tone;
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
// Only the administration pages open CDK overlays (row menus); providing the overlay defaults here keeps the
// overlay module out of the initial bundle.
export const routes: Routes = [
  {
    path: '',
    providers: [provideSpartanHlm()],
    children: [
      { path: 'accounts', component: Accounts },
      { path: 'invites', component: Invites },
      { path: 'tls', component: TLS },
      { path: 'tls/:host', component: TLS },
    ],
  },
];
