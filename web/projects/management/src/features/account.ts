import { Component, inject } from '@angular/core';
import { ActivatedRoute, RouterLink, Routes } from '@angular/router';
import { DatePipe } from '@angular/common';
import { HlmButton } from '@spartan-ng/helm/button';
import { Wire } from '@shared/api/client';
import { State } from '../core/state';
import { List, listing } from '../core/list';
import { Facts, PageHeader, Status, initials, tabList, tabTrigger } from '../core/ui';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmAvatarImports } from '@spartan-ng/helm/avatar';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideBan, lucideLogOut, lucidePencil, lucideUnlink, lucideUserPlus } from '@ng-icons/lucide';

// Account settings (SimUI settings page): route tabs, then profile details, identities or sessions.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    RouterLink,
    HlmButton,
    HlmTableImports,
    HlmCardImports,
    HlmAvatarImports,
    DatePipe,
    List,
    PageHeader,
    Facts,
    Status,
    NgIcon,
  ],
  providers: [provideIcons({ lucideLogOut, lucideBan, lucideUnlink, lucidePencil, lucideUserPlus })],
  template: `
    <fp-page-header title="Account">
      <p description>Your profile, the forge identities linked to it and where you are signed in.</p>
    </fp-page-header>
    <div class="group/tabs -mt-2 overflow-x-auto border-b" data-orientation="horizontal">
      <nav aria-label="Account sections" data-variant="line" [class]="tabList">
        @for (tab of tabs; track tab[0]) {
          <a
            [class]="tabTrigger"
            [routerLink]="tab[1]"
            [attr.data-active]="(section || 'profile') === tab[0] ? '' : null"
            [attr.aria-current]="(section || 'profile') === tab[0] ? 'page' : null"
            >{{ tab[2] }}</a
          >
        }
      </nav>
    </div>
    @if (s.me.data(); as me) {
      @switch (section) {
        @case ('identities') {
          <section hlmCard>
            <div hlmCardHeader>
              <h2 hlmCardTitle>Linked identities</h2>
              <p hlmCardDescription>
                @if (me.identities.length <= 1) {
                  Link another identity before removing the last one.
                } @else {
                  Forge accounts that can sign in to this account.
                }
              </p>
            </div>
            <div hlmTableContainer class="border-t">
              <table hlmTable>
                <thead hlmTHead>
                  <tr hlmTr>
                    <th hlmTh scope="col" class="ps-4">Identity</th>
                    <th hlmTh scope="col">Status</th>
                    <th hlmTh scope="col" class="pe-4 text-end"><span class="sr-only">Actions</span></th>
                  </tr>
                </thead>
                <tbody hlmTBody>
                  @for (i of me.identities; track i.id) {
                    <tr hlmTr>
                      <td hlmTd class="ps-4 font-medium" translate="no">{{ i.forge }}/{{ i.username }}</td>
                      <td hlmTd>
                        <fp-status
                          [value]="i.logged_in ? 'connected' : 'login expired'"
                          [label]="i.logged_in ? 'Connected' : 'Login expired'"
                        />
                      </td>
                      <td hlmTd class="pe-4 text-end">
                        <button
                          hlmBtn
                          variant="outline"
                          size="sm"
                          [disabled]="me.identities.length <= 1"
                          (click)="unlink(i)"
                        >
                          <ng-icon name="lucideUnlink" aria-hidden="true" />Unlink
                        </button>
                      </td>
                    </tr>
                  }
                </tbody>
              </table>
            </div>
          </section>
          <section hlmCard>
            <div hlmCardHeader>
              <h2 hlmCardTitle>Link an identity</h2>
              <p hlmCardDescription>
                Link each forge account you use so its namespaces and repositories are available here.
              </p>
            </div>
            <div hlmCardContent class="flex flex-wrap gap-2">
              @for (f of s.providers(); track f.host) {
                <button hlmBtn variant="outline" (click)="s.login(f.host, true)">
                  <ng-icon name="lucideUserPlus" aria-hidden="true" />Link with {{ f.host }}
                </button>
              }
            </div>
          </section>
        }
        @case ('sessions') {
          <section hlmCard>
            <div hlmCardHeader>
              <h2 hlmCardTitle>Sessions</h2>
              <p hlmCardDescription>Browsers and CLI clients signed in to your account.</p>
              <div hlmCardAction>
                <button hlmBtn variant="outline" size="sm" (click)="others()">
                  <ng-icon name="lucideLogOut" aria-hidden="true" />Sign out everywhere else
                </button>
              </div>
            </div>
            <div hlmCardContent>
              <fp-list [list]="list" [page]="sessions.data()" [error]="sessions.error()">
                <div hlmTableContainer class="ring-foreground/10 ring-1">
                  <table hlmTable>
                    <thead hlmTHead>
                      <tr hlmTr>
                        <th hlmTh scope="col" class="ps-3">Client</th>
                        <th hlmTh scope="col">Created</th>
                        <th hlmTh scope="col">Last used</th>
                        <th hlmTh scope="col">Expires</th>
                        <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
                      </tr>
                    </thead>
                    <tbody hlmTBody>
                      @for (row of sessions.data()?.items; track row.id) {
                        <tr hlmTr>
                          <td hlmTd class="ps-3">
                            <span class="inline-flex items-center gap-2"
                              >{{ row.client }}
                              @if (row.current) {
                                <fp-status value="Current" />
                              }
                            </span>
                          </td>
                          <td hlmTd class="tabular-nums">{{ row.created_at | date: 'medium' }}</td>
                          <td hlmTd class="tabular-nums">{{ row.last_used_at | date: 'medium' }}</td>
                          <td hlmTd class="tabular-nums">{{ row.expires_at | date: 'medium' }}</td>
                          <td hlmTd class="pe-3 text-end">
                            <button hlmBtn variant="outline" size="sm" (click)="revoke(row)">
                              <ng-icon name="lucideBan" aria-hidden="true" />Revoke
                            </button>
                          </td>
                        </tr>
                      }
                    </tbody>
                  </table>
                </div>
              </fp-list>
            </div>
          </section>
        }
        @default {
          <section hlmCard>
            <div hlmCardHeader>
              <h2 hlmCardTitle>Profile</h2>
              <p hlmCardDescription>How you appear to other people on this server.</p>
              @if (s.admin()) {
                <div hlmCardAction>
                  <a hlmBtn variant="outline" size="sm" routerLink="/admin/accounts"
                    ><ng-icon name="lucidePencil" aria-hidden="true" />Rename in Accounts</a
                  >
                </div>
              }
            </div>
            <div hlmCardContent class="grid gap-5">
              <div class="flex items-center gap-3">
                <span hlmAvatar class="size-10" aria-hidden="true"
                  ><span hlmAvatarFallback>{{ initials(me.account.name) }}</span></span
                >
                <div class="grid">
                  <span class="text-sm font-medium">{{ me.account.name }}</span>
                  <span class="text-muted-foreground text-xs">{{ me.account.role }}</span>
                </div>
              </div>
              <dl fpFacts>
                <dt>Name</dt>
                <dd>{{ me.account.name }}</dd>
                <dt>Account</dt>
                <dd>#{{ me.account.id }}</dd>
                <dt>Role</dt>
                <dd><fp-status [value]="me.account.role" /></dd>
                <dt>Joined</dt>
                <dd>{{ me.account.created_at | date: 'medium' }}</dd>
              </dl>
            </div>
          </section>
        }
      }
    }
  `,
})
class Account {
  readonly s = inject(State);
  readonly section = inject(ActivatedRoute).snapshot.routeConfig?.path;
  readonly tabs = [
    ['profile', '/account', 'Profile'],
    ['identities', '/account/identities', 'Identities'],
    ['sessions', '/account/sessions', 'Sessions'],
  ];
  readonly tabList = tabList;
  readonly tabTrigger = tabTrigger;
  readonly initials = initials;
  readonly list = listing('created_at', 'last_used_at', 'expires_at');
  readonly sessions = this.s.query(
    () => ['sessions', this.list.query()],
    () => this.s.api.get('/api/v1/me/sessions', { params: { query: this.list.query() } }),
    () => this.section === 'sessions',
  );
  async unlink(i: Wire['Identity']) {
    if (
      await this.s.confirm(
        'Unlink ' + i.forge + '/' + i.username + '?',
        'This can disable its personal namespace, remove memberships and orphan groups without another owner.',
      )
    )
      this.s.write(this.s.api.delete('/api/v1/me/identities/{id}', { params: { path: { id: i.id } } }));
  }
  async revoke(row: Wire['Session']) {
    if (
      await this.s.confirm(
        'Revoke this session?',
        row.current ? 'This signs you out now.' : 'This client must sign in again.',
      )
    )
      this.s.write(this.s.api.delete('/api/v1/me/sessions/{id}', { params: { path: { id: row.id } } }), () => {
        if (row.current) this.s.end(true);
      });
  }
  async others() {
    if (
      await this.s.confirm(
        'Sign out everywhere else?',
        'All other browsers and CLI sessions will need to sign in again.',
      )
    )
      this.s.write(this.s.api.delete('/api/v1/me/sessions', { params: { query: { except_current: true } } }));
  }
}
export const routes: Routes = ['', 'sessions', 'identities'].map((path) => ({ path, component: Account }));
