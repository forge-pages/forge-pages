import { Owner } from './owner';
import { Component, computed, inject, signal } from '@angular/core';
import { ActivatedRoute, RouterLink, Routes } from '@angular/router';
import { DatePipe } from '@angular/common';
import { toSignal } from '@angular/core/rxjs-interop';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { List, listing } from '../core/list';
import { State, message } from '../core/state';

@Component({
  imports: [Owner, List, RouterLink, HlmButton, HlmInput, DatePipe],
  template: `
    <h1>Namespaces</h1>
    <p>Membership vouches for ownership and grants no project rights. Use an identity with ownership on the forge.</p>
    <label
      >Namespace<input hlmInput #ns (input)="target.set(ns.value)" placeholder="host/owner or host/group/subgroup"
    /></label>
    <fp-owner #owner [namespace]="target()" /><button hlmBtn (click)="join(ns.value, owner.choice())">
      Enable or join
    </button>
    <fp-list [list]="list" [page]="namespaces.data()" [error]="namespaces.error()">
      @for (n of namespaces.data()?.items; track n.namespace) {
        <div class="row">
          <a [routerLink]="'/namespaces/' + n.namespace">{{ n.namespace }}</a><span
            >{{ n.kind }} · {{ n.member_count }} members<small
              >Enabled by {{ n.enabled_by_name || 'unknown' }} · {{ n.enabled_at | date: 'medium' }}</small
            ></span
          >
          @if (!n.member_count) {
            <strong>⚠ Orphaned</strong>
          } @else {
            Enabled
          }
        </div>
      } @empty {
        <p>
          No namespaces found. <a routerLink="/account/identities">Link an identity</a> or enable a namespace above.
        </p>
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
  imports: [Owner, List, RouterLink, HlmButton],
  template: `
    <h1>{{ name() }}</h1>
    @if (current(); as n) {
      <p>{{ n.kind }} · Enabled by {{ n.enabled_by_name }} · {{ n.member_count }} members</p>
      @if (!n.member_count) {
        <p class="warning">Orphaned. A verified owner can join.</p>
      }
    } @else if (info.isError()) {
      <p role="alert">Not enabled or unavailable. {{ message(info.error()) }}</p>
    }
    <a routerLink="/projects" [queryParams]="{ namespace: name() }">View projects</a>
    <h2>Members</h2>
    <p>
      Membership confirms ownership without granting project access. A personal namespace can't be left; disable it
      instead. Removing its member disables it, and a group without members becomes orphaned.
    </p>
    <fp-owner #owner [namespace]="name()" />
    <div class="line">
      <button hlmBtn (click)="join(owner.choice())">Enable or join</button>
      @if (own() && current()?.kind !== 'user') {
        <button hlmBtn variant="outline" (click)="leave()">Leave</button>
      }
    </div>
    <fp-list [list]="list" [page]="members.data()" [error]="members.error()">
      @for (m of members.data()?.items; track m.identity) {
        <div class="row">
          <strong
            >{{ m.identity }}<small>{{ m.account_name }} #{{ m.account_id }}</small></strong
          >
          <span>{{ statuses[m.status] ?? m.status }}</span>
          @if (m.capabilities.remove) {
            <button hlmBtn variant="outline" (click)="leave(m.identity)">Remove member</button>
          }
        </div>
      }
    </fp-list>
    @if (current()?.capabilities?.delete && impact.data(); as data) {
      <section>
        <h2>Disable namespace</h2>
        <p>
          Block new deployments while keeping existing sites online. Visible affected projects, including nested groups,
          are listed below.
        </p>
        @for (row of data.items; track row.name) {
          <p>{{ row.name }}</p>
        }
        <div class="line">
          <button hlmBtn variant="outline" [disabled]="data.page === 1" (click)="page.set(data.page - 1)">
            Previous
          </button>
          <button
            hlmBtn
            variant="outline"
            [disabled]="data.page * data.page_size >= data.total"
            (click)="page.set(data.page + 1)"
          >
            Next
          </button>
        </div>
        <p><button hlmBtn (click)="disable(false)">Disable</button></p>
      </section>
      <section class="danger">
        <h2>Danger zone</h2>
        <p>Also remove all affected sites. Some projects may be hidden.</p>
        <button hlmBtn variant="destructive" (click)="disable(true)">Disable and delete projects</button>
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
  readonly statuses: Record<string, string> = {
    owner: 'Verified owner',
    not_owner: '⚠ No longer owner',
    unverified: '⚠ Ownership not verified',
  };
  // A failed refetch keeps the previous data; a namespace that was just disabled must not look enabled.
  readonly current = computed(() => (this.info.isError() ? undefined : this.info.data()));
  readonly own = computed(() => this.members.data()?.items.some((m) => m.account_id === this.s.account()?.id));
  readonly page = signal(1);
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
