import { Expiry } from '../core/expiry';
import { Component, inject } from '@angular/core';
import { ActivatedRoute, RouterLink, Routes } from '@angular/router';
import { DatePipe } from '@angular/common';
import { HlmButton } from '@spartan-ng/helm/button';
import { Wire } from '@shared/api/client';
import { Auth, loginError } from '../core/auth';
import { Confirm } from '../core/confirm';
import { message } from '../core/errors';
import { namespaceChanges, Server } from '../core/server';
import { Session } from '../core/session';
import { listing, ListImports } from '../core/list';
import { RouteTabs } from '../core/route-tabs';
import { Alert, Facts, ForgeLink, Loading, PageHeader, Status, initials } from '../core/ui';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmAvatarImports } from '@spartan-ng/helm/avatar';
import { NgIcon } from '@ng-icons/core';

// Account settings (SimUI settings page): route tabs, then profile details, identities or sessions.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    Expiry,
    RouterLink,
    HlmButton,
    HlmTableImports,
    HlmCardImports,
    HlmAvatarImports,
    DatePipe,
    ListImports,
    Alert,
    Loading,
    PageHeader,
    RouteTabs,
    Facts,
    ForgeLink,
    Status,
    NgIcon,
  ],
  template: `
    <fp-page-header title="Account">
      <p description>Your profile, the forge identities linked to it and where you are signed in.</p>
    </fp-page-header>
    <fp-route-tabs label="Account sections" [tabs]="tabs" />
    @if (server.me.error()) {
      <fp-alert tone="error">{{ message(server.me.error()) }}</fp-alert>
    } @else if (!server.me.data()) {
      <fp-loading />
    }
    @if (server.me.data(); as me) {
      @switch (section) {
        @case ('identities') {
          @if (linkError) {
            <fp-alert tone="error" title="Identity not linked">{{ loginError(linkError) }}</fp-alert>
          }
          <section hlmCard>
            <div hlmCardHeader>
              <h2 hlmCardTitle>Linked identities</h2>
              <p hlmCardDescription>
                Forge identities that can sign in to this account.
                @if (me.identities.length <= 1) {
                  Link another one before you unlink this one.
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
                      <td hlmTd class="ps-4 font-medium">
                        <fp-forge-link
                          what="User"
                          [forge]="i.forge"
                          [url]="i.forge_url"
                          [text]="i.forge + '/' + i.username"
                        />
                      </td>
                      <td hlmTd data-label="Status">
                        <fp-status
                          [value]="i.logged_in ? 'connected' : 'login expired'"
                          [label]="i.logged_in ? 'Connected' : 'Login expired'"
                        />
                      </td>
                      <td hlmTd class="pe-4 text-end">
                        @if (!i.logged_in) {
                          @for (f of server.loginForges(); track f.host) {
                            @if (f.host === i.forge) {
                              <button hlmBtn variant="link" (click)="auth.login(f.host, true)">Reconnect</button>
                            }
                          }
                        }
                        <button
                          hlmBtn
                          variant="outline"
                          size="sm"
                          [disabled]="me.identities.length <= 1"
                          (click)="unlink(i)"
                        >
                          Unlink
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
                Link each identity you use so its namespaces and repositories are available here.
              </p>
            </div>
            <div hlmCardContent class="flex flex-wrap gap-2">
              @for (f of server.loginForges(); track f.host) {
                <button hlmBtn variant="outline" (click)="auth.login(f.host, true)">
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
                <button hlmBtn variant="outline" size="sm" (click)="others()">Sign out everywhere else</button>
              </div>
            </div>
            <div hlmCardContent>
              <fp-list [list]="list" [page]="sessions.data()" [error]="sessions.error()" compact>
                <div hlmTableContainer class="ring-foreground/10 ring-1">
                  <table hlmTable>
                    <thead hlmTHead>
                      <tr hlmTr>
                        <th hlmTh scope="col" class="ps-3">Client</th>
                        <th hlmTh fpSort="created_at" [list]="list">Signed in</th>
                        <th hlmTh fpSort="last_used_at" [list]="list">Last used</th>
                        <th hlmTh fpSort="expires_at" [list]="list">Expires</th>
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
                          <td hlmTd data-label="Signed in" class="tabular-nums">{{ row.created_at | date }}</td>
                          <td hlmTd data-label="Last used" class="tabular-nums">{{ row.last_used_at | date }}</td>
                          <td hlmTd data-label="Expires" class="tabular-nums">
                            {{ row.expires_at | date }}<fp-expiry [expires]="row.expires_at" />
                          </td>
                          <td hlmTd class="pe-3 text-end">
                            <button hlmBtn variant="outline" size="sm" (click)="revoke(row)">
                              {{ row.current ? 'Sign out' : 'Revoke' }}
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
              @if (session.admin()) {
                <div hlmCardAction>
                  <a
                    hlmBtn
                    variant="outline"
                    size="sm"
                    routerLink="/admin/accounts"
                    [queryParams]="{ q: me.account.name }"
                    >Rename in Accounts</a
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
                  <span class="text-muted-foreground text-xs">Account #{{ me.account.id }}</span>
                </div>
              </div>
              <dl fpFacts>
                <dt>Role</dt>
                <dd><fp-status [value]="me.account.role" /></dd>
                <dt>Joined</dt>
                <dd>{{ me.account.created_at | date }}</dd>
              </dl>
            </div>
          </section>
        }
      }
    }
  `,
})
class Account {
  readonly auth = inject(Auth);
  private readonly confirm = inject(Confirm);
  readonly server = inject(Server);
  readonly session = inject(Session);
  readonly section = inject(ActivatedRoute).snapshot.routeConfig?.path;
  readonly tabs = [
    { path: '', label: 'Profile' },
    { path: 'identities', label: 'Identities' },
    { path: 'sessions', label: 'Sessions' },
  ].map(({ path, label }) => ({
    label,
    url: path ? '/account/' + path : '/account',
    active: (this.section ?? '') === path,
  }));
  // Linking comes back here with the reason when it fails (main.ts).
  readonly loginError = loginError;
  readonly message = message;
  readonly linkError = inject(ActivatedRoute).snapshot.queryParamMap.get('error');
  readonly initials = initials;
  readonly list = listing(['created_at', 'last_used_at', 'expires_at']);
  readonly sessions = this.server.query(
    () => ['me', 'sessions', this.list.query()],
    () => this.server.api.get('/api/v1/me/sessions', { params: { query: this.list.query() } }),
    () => this.section === 'sessions',
  );
  async unlink(i: Wire['Identity']) {
    if (
      await this.confirm.ask(
        'Unlink identity',
        'Unlink ' + i.forge + '/' + i.username + '?',
        'This can disable its personal namespace, remove memberships and orphan groups without another owner.',
      )
    )
      void this.server.write(this.server.api.delete('/api/v1/me/identities/{id}', { params: { path: { id: i.id } } }), {
        changes: [['me'], ...namespaceChanges],
        done: () => 'Unlinked ' + i.forge + '/' + i.username + '.',
      });
  }
  async revoke(row: Wire['Session']) {
    if (
      await this.confirm.ask(
        row.current ? 'Sign out' : 'Revoke session',
        row.current ? 'Sign out of this session?' : 'Revoke ' + row.client + '?',
        row.current ? 'This signs you out now.' : 'This client must sign in again.',
      )
    )
      void this.server.write(this.server.api.delete('/api/v1/me/sessions/{id}', { params: { path: { id: row.id } } }), {
        changes: [['me', 'sessions']],
        done: () => {
          if (row.current) this.session.end(true);
          return 'Session revoked.';
        },
      });
  }
  async others() {
    if (
      await this.confirm.ask(
        'Sign out everywhere else',
        'Sign out everywhere else?',
        'All other browsers and CLI sessions will need to sign in again.',
      )
    )
      void this.server.write(
        this.server.api.delete('/api/v1/me/sessions', { params: { query: { except_current: true } } }),
        { changes: [['me', 'sessions']], done: () => 'Signed out everywhere else.' },
      );
  }
}
export const routes: Routes = ['', 'sessions', 'identities'].map((path) => ({ path, component: Account }));
