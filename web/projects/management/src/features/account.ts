import { Component, inject } from '@angular/core';
import { ActivatedRoute, RouterLink, Routes } from '@angular/router';
import { DatePipe } from '@angular/common';
import { HlmButton } from '@spartan-ng/helm/button';
import { Wire } from '@shared/api/client';
import { State } from '../core/state';
import { List, listing } from '../core/list';
import { tone } from '../core/ui';

@Component({
  imports: [RouterLink, HlmButton, DatePipe, List],
  template: `
    <h1>Account</h1>
    <nav class="tabs" aria-label="Account sections">
      @for (tab of tabs; track tab[0]) {
        <a
          [routerLink]="tab[1]"
          [class.current]="(section || 'profile') === tab[0]"
          [attr.aria-current]="(section || 'profile') === tab[0] ? 'page' : null"
          >{{ tab[2] }}</a
        >
      }
    </nav>
    @if (s.me.data(); as me) {
      @switch (section) {
        @case ('identities') {
          <section>
            <div class="card-head"><h2>Linked identities</h2></div>
            <table class="table">
              <thead>
                <tr>
                  <th scope="col">Identity</th>
                  <th scope="col">Status</th>
                  <th scope="col" class="actions"><span class="sr-only">Actions</span></th>
                </tr>
              </thead>
              <tbody>
                @for (i of me.identities; track i.id) {
                  <tr>
                    <td data-label="Identity">
                      <strong translate="no">{{ i.forge }}/{{ i.username }}</strong>
                    </td>
                    <td data-label="Status">
                      <span [class]="tone(i.logged_in ? 'connected' : 'login expired')">{{
                        i.logged_in ? 'Connected' : 'Login expired'
                      }}</span>
                    </td>
                    <td class="actions">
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
            @if (me.identities.length <= 1) {
              <p class="muted">Link another identity before removing the last one.</p>
            }
          </section>
          <section>
            <div class="card-head"><h2>Link an identity</h2></div>
            <p class="muted">Link each forge account you use so its namespaces and repositories are available here.</p>
            <div class="line">
              @for (f of s.providers(); track f.host) {
                <button hlmBtn variant="outline" (click)="s.login(f.host, true)">Link with {{ f.host }}</button>
              }
            </div>
          </section>
        }
        @case ('sessions') {
          <div class="card-head">
            <h2>Sessions</h2>
            <div class="head-actions">
              <button hlmBtn variant="outline" (click)="others()">Sign out everywhere else</button>
            </div>
          </div>
          <fp-list [list]="list" [page]="sessions.data()" [error]="sessions.error()">
            <table class="table">
              <thead>
                <tr>
                  <th scope="col">Client</th>
                  <th scope="col">Created</th>
                  <th scope="col">Last used</th>
                  <th scope="col">Expires</th>
                  <th scope="col" class="actions"><span class="sr-only">Actions</span></th>
                </tr>
              </thead>
              <tbody>
                @for (row of sessions.data()?.items; track row.id) {
                  <tr>
                    <td data-label="Client">
                      <span class="line"
                        >{{ row.client }}
                        @if (row.current) {
                          <span class="badge">Current</span>
                        }
                      </span>
                    </td>
                    <td data-label="Created" class="date">{{ row.created_at | date: 'medium' }}</td>
                    <td data-label="Last used" class="date">{{ row.last_used_at | date: 'medium' }}</td>
                    <td data-label="Expires" class="date">{{ row.expires_at | date: 'medium' }}</td>
                    <td class="actions">
                      <button hlmBtn variant="outline" size="sm" (click)="revoke(row)">Revoke</button>
                    </td>
                  </tr>
                }
              </tbody>
            </table>
          </fp-list>
        }
        @default {
          <section>
            <div class="card-head">
              <h2>Profile</h2>
              @if (s.admin()) {
                <div class="head-actions">
                  <a hlmBtn variant="outline" size="sm" routerLink="/admin/accounts">Rename in Accounts</a>
                </div>
              }
            </div>
            <dl class="facts">
              <dt>Name</dt>
              <dd>{{ me.account.name }}</dd>
              <dt>Account</dt>
              <dd>#{{ me.account.id }}</dd>
              <dt>Role</dt>
              <dd>
                <span class="badge">{{ me.account.role }}</span>
              </dd>
              <dt>Joined</dt>
              <dd>{{ me.account.created_at | date: 'medium' }}</dd>
            </dl>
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
  readonly tone = tone;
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
