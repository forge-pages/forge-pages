import { Owner } from './owner';
import { Component, computed, inject, signal } from '@angular/core';
import { ActivatedRoute, RouterLink, Routes } from '@angular/router';
import { DatePipe } from '@angular/common';
import { toSignal } from '@angular/core/rxjs-interop';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { List, listing } from '../core/list';
import { State, message } from '../core/state';
import { Empty, tone } from '../core/ui';

@Component({
  imports: [Owner, List, RouterLink, HlmButton, HlmInput, DatePipe, Empty],
  template: `
    <h1>Namespaces</h1>
    <section>
      <div class="card-head"><h2>Enable or join a namespace</h2></div>
      <p class="muted">
        Membership vouches for ownership and grants no project rights. Use an identity with ownership on the forge.
      </p>
      <div class="form-row">
        <label
          >Namespace<input
            hlmInput
            #ns
            autocomplete="off"
            spellcheck="false"
            (input)="target.set(ns.value)"
            placeholder="host/owner or host/group/subgroup"
        /></label>
        <fp-owner #owner [namespace]="target()" />
        <button hlmBtn (click)="join(ns.value, owner.choice())">Enable or join</button>
      </div>
    </section>
    <fp-list [list]="list" [page]="namespaces.data()" [error]="namespaces.error()">
      @if (namespaces.data()?.items?.length) {
        <table class="table">
          <thead>
            <tr>
              <th scope="col">Namespace</th>
              <th scope="col">Kind</th>
              <th scope="col" class="num">Members</th>
              <th scope="col">Enabled</th>
              <th scope="col">Status</th>
            </tr>
          </thead>
          <tbody>
            @for (n of namespaces.data()?.items; track n.namespace) {
              <tr>
                <td data-label="Namespace">
                  <a translate="no" [routerLink]="'/namespaces/' + n.namespace">{{ n.namespace }}</a>
                </td>
                <td data-label="Kind">{{ n.kind }}</td>
                <td data-label="Members" class="num">{{ n.member_count }}</td>
                <td data-label="Enabled" class="date">
                  {{ n.enabled_at | date: 'medium' }}<small>by {{ n.enabled_by_name || 'unknown' }}</small>
                </td>
                <td data-label="Status">
                  @if (!n.member_count) {
                    <span class="badge bad">Orphaned</span>
                  } @else {
                    <span class="badge">Enabled</span>
                  }
                </td>
              </tr>
            }
          </tbody>
        </table>
      } @else {
        <fp-empty icon="lucideBoxes" title="No namespaces yet"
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

@Component({
  imports: [Owner, List, RouterLink, HlmButton, DatePipe, Empty],
  template: `
    <div class="page-head">
      <h1 translate="no">{{ name() }}</h1>
      <div class="head-actions">
        <a hlmBtn variant="outline" routerLink="/projects" [queryParams]="{ namespace: name() }">View projects</a>
      </div>
    </div>
    @if (current(); as n) {
      @if (!n.member_count) {
        <p class="warning">Orphaned. A verified owner can join.</p>
      }
      <section>
        <dl class="facts">
          <dt>Kind</dt>
          <dd>{{ n.kind }}</dd>
          <dt>Enabled</dt>
          <dd>
            {{ n.enabled_at | date: 'medium' }}<small>by {{ n.enabled_by_name || 'unknown' }}</small>
          </dd>
          <dt>Members</dt>
          <dd>{{ n.member_count }}</dd>
        </dl>
      </section>
    } @else if (info.isError()) {
      <p role="alert">Not enabled or unavailable. {{ message(info.error()) }}</p>
    }
    <section>
      <div class="card-head"><h2>Your membership</h2></div>
      <p class="muted">
        Membership confirms ownership without granting project access. A personal namespace can't be left; disable it
        instead. Removing its member disables it, and a group without members becomes orphaned.
      </p>
      <div class="form-row">
        <fp-owner #owner [namespace]="name()" />
        <button hlmBtn (click)="join(owner.choice())">Enable or join</button>
        @if (own() && current()?.kind !== 'user') {
          <button hlmBtn variant="outline" (click)="leave()">Leave</button>
        }
      </div>
    </section>
    <section>
      <div class="card-head"><h2>Members</h2></div>
      <fp-list [list]="list" [page]="members.data()" [error]="members.error()">
        @if (members.data()?.items?.length) {
          <table class="table">
            <thead>
              <tr>
                <th scope="col">Identity</th>
                <th scope="col">Account</th>
                <th scope="col">Ownership</th>
                <th scope="col" class="actions"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody>
              @for (m of members.data()?.items; track m.identity) {
                <tr>
                  <td data-label="Identity">
                    <strong translate="no">{{ m.identity }}</strong>
                  </td>
                  <td data-label="Account">
                    {{ m.account_name }} <span class="muted">#{{ m.account_id }}</span>
                  </td>
                  <td data-label="Ownership">
                    <span [class]="tone(m.status)">{{ statuses[m.status] ?? m.status }}</span>
                  </td>
                  <td class="actions">
                    @if (m.capabilities.remove) {
                      <button hlmBtn variant="outline" size="sm" (click)="leave(m.identity)">Remove member</button>
                    }
                  </td>
                </tr>
              }
            </tbody>
          </table>
        } @else if (members.isSuccess()) {
          <fp-empty icon="lucideUsers" title="No members"
            >A verified owner can join to vouch for this namespace.</fp-empty
          >
        }
      </fp-list>
    </section>
    @if (current()?.capabilities?.delete && impact.data(); as data) {
      <section>
        <div class="card-head">
          <h2>Disable namespace</h2>
          <div class="head-actions">
            <button hlmBtn variant="outline" size="sm" (click)="disable(false)">Disable</button>
          </div>
        </div>
        <p class="muted">Block new deployments while keeping existing sites online.</p>
        @if (data.total) {
          <details class="more">
            <summary>
              {{ data.total }} affected {{ data.total === 1 ? 'project' : 'projects' }}, including nested groups
            </summary>
            <ul class="grid-list">
              @for (row of data.items; track row.name) {
                <li translate="no">{{ row.name }}</li>
              }
            </ul>
            @if (data.total > data.page_size) {
              <div class="line pager">
                <small
                  >{{ 1 + (data.page - 1) * data.page_size }}–{{ min(data.page * data.page_size, data.total) }} of
                  {{ data.total }}</small
                >
                <button
                  hlmBtn
                  variant="outline"
                  size="sm"
                  [disabled]="data.page === 1"
                  (click)="page.set(data.page - 1)"
                >
                  Previous
                </button>
                <button
                  hlmBtn
                  variant="outline"
                  size="sm"
                  [disabled]="data.page * data.page_size >= data.total"
                  (click)="page.set(data.page + 1)"
                >
                  Next
                </button>
              </div>
            }
          </details>
        } @else {
          <p class="muted">No visible projects are affected.</p>
        }
      </section>
      <section class="danger">
        <div class="card-head"><h2>Danger zone</h2></div>
        <div class="line">
          <p>Also remove all affected sites. Some projects may be hidden.</p>
          <button hlmBtn variant="destructive" class="push" (click)="disable(true)">Disable and delete projects</button>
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
  readonly tone = tone;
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
