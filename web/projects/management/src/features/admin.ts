import { Component, computed, inject, signal } from '@angular/core';
import { ActivatedRoute, RouterLink, Routes } from '@angular/router';
import { DatePipe } from '@angular/common';
import { FormField, form } from '@angular/forms/signals';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { Wire } from '@shared/api/client';
import { State, message } from '../core/state';
import { List, listing } from '../core/list';

@Component({
  imports: [HlmButton, HlmInput, DatePipe, List, FormField],
  template: `
    <h1>Invites</h1>
    <section>
      <label>Expiry duration<input hlmInput [formField]="fields.expires" /></label>
      <label class="line"><input type="checkbox" [formField]="fields.admin" />Grant administrator access</label>
      <button hlmBtn (click)="create()">Create invite</button>
    </section>
    <fp-list [list]="list" [page]="invites.data()" [error]="invites.error()">
      @for (i of invites.data()?.items; track i.id) {
        <div class="row">
          <strong
            >#{{ i.id }} · {{ i.role }} · {{ i.status
            }}<small>By {{ i.created_by_name }} #{{ i.created_by }}</small></strong
          >
          <div>
            Expires {{ i.expires_at | date: 'medium' }}
            @if (i.redeemed_at) {
              <small>Redeemed by {{ i.redeemed_by_name }} · {{ i.redeemed_at | date: 'medium' }}</small>
            }
          </div>
          @if (i.status === 'open') {
            <button hlmBtn variant="outline" (click)="revoke(i.id)">Revoke</button>
          }
        </div>
      } @empty {
        <p>No invites.</p>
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
  readonly fields = form(this.model);
  async create() {
    if (this.model().admin && !(await this.s.confirm('Invite an administrator?', 'This grants full instance access.')))
      return;
    this.s.write(this.s.api.post('/api/v1/invites', { body: this.model() }), (i) => {
      this.model.set({ admin: false, expires: '7d' });
      if (!i.code) return;
      const entries: [string, string][] = [
        ['Invite code', i.code],
        ['CLI command', this.s.command() + ' --invite ' + i.code],
      ];
      if (i.browser_url) entries.push(['Browser link', i.browser_url]);
      this.s.secrets.set(entries);
    });
  }
  async revoke(id: number) {
    if (await this.s.confirm('Revoke invite #' + id + '?', 'This code will stop working.'))
      this.s.write(this.s.api.delete('/api/v1/invites/{id}', { params: { path: { id } } }));
  }
}

@Component({
  imports: [List, HlmButton, HlmInput],
  template: `
    <h1>Accounts</h1>
    <fp-list [list]="list" [page]="accounts.data()" [error]="accounts.error()">
      @for (a of accounts.data()?.items; track a.id) {
        <section>
          <h2>{{ a.name }} · #{{ a.id }} · {{ a.role }}</h2>
          <p>
            Identities ·
            @for (i of a.identities; track i.id) {
              {{ i.forge }}/{{ i.username }}{{ $last ? '' : ', ' }}
            }
          </p>
          @if (a.personal_namespaces.length) {
            <p>Personal namespaces · {{ a.personal_namespaces.join(', ') }}</p>
          }
          <label>Account name<input hlmInput #name [value]="a.name" /></label>
          <div class="line">
            <button hlmBtn variant="outline" [disabled]="!name.value.trim()" (click)="rename(a.id, name.value)">
              Rename
            </button>
            @if (!last(a)) {
              <button hlmBtn variant="outline" (click)="role(a)">
                {{ a.role === 'admin' ? 'Demote' : 'Promote' }}
              </button>
            }
            @if (a.id !== s.account()?.id) {
              <button hlmBtn variant="outline" (click)="revoke(a)">Revoke all sessions</button>
              @if (a.capabilities?.delete && !last(a)) {
                <button hlmBtn variant="destructive" (click)="page.set(1); review.set(a.id)">Review removal</button>
              }
            }
          </div>
          @if (review() === a.id) {
            <h3>Removal impact</h3>
            <p>Tokens and sessions are revoked. Personal namespaces can be disabled and groups orphaned.</p>
            @if (impact.error()) {
              <p role="alert">{{ message(impact.error()) }}</p>
            } @else if (impact.data(); as result) {
              @for (row of result.items; track $index) {
                <p>{{ row.kind }} · {{ row.name }} · {{ row.action }}</p>
              }
              <div class="line">
                <button hlmBtn variant="outline" [disabled]="result.page <= 1" (click)="page.set(result.page - 1)">
                  Previous
                </button>
                <button
                  hlmBtn
                  variant="outline"
                  [disabled]="result.page * result.page_size >= result.total"
                  (click)="page.set(result.page + 1)"
                >
                  Next
                </button>
                <button hlmBtn variant="destructive" (click)="remove(a)">Remove account</button>
              </div>
            }
          }
        </section>
      }
    </fp-list>
  `,
})
class Accounts {
  readonly s = inject(State);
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
  rename(id: number, name: string) {
    this.s.write(
      this.s.api.patch('/api/v1/users/{id}', { params: { path: { id } }, body: { name } }),
      () => void this.s.init(),
    );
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
  imports: [List, RouterLink, HlmButton, DatePipe],
  template: `
    <h1>Managed certificates</h1>
    @if (s.info.data()?.managed_tls) {
      <fp-list [list]="list" [page]="tls.data()" [error]="tls.error()">
        @for (t of rows(); track t.hostname) {
          <section>
            <h2>
              <a [routerLink]="['/admin/tls', t.hostname]">{{ t.hostname }}</a> · {{ t.state }}
            </h2>
            <p>
              Expires {{ (t.expires_at | date: 'medium') || 'unknown' }} · Next attempt
              {{ (t.next_attempt | date: 'medium') || 'unscheduled' }}
            </p>
            @if (t.last_error || t.renewal_error) {
              <p class="warning">{{ t.last_error }} {{ t.renewal_error }}</p>
            }
            <button hlmBtn (click)="retry(t.hostname)">Retry TLS</button>
          </section>
        } @empty {
          <p>No matching certificates.</p>
        }
      </fp-list>
    } @else if (s.info.isSuccess()) {
      <p>Managed certificates are disabled.</p>
    }
  `,
})
class TLS {
  readonly s = inject(State);
  readonly list = listing('hostname', 'state');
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
