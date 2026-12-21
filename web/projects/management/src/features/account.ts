import { Component, inject } from '@angular/core';
import { ActivatedRoute, RouterLink, Routes } from '@angular/router';
import { DatePipe } from '@angular/common';
import { HlmButton } from '@spartan-ng/helm/button';
import { Wire } from '@shared/api/client';
import { State } from '../core/state';
import { List, listing } from '../core/list';

@Component({
  imports: [RouterLink, HlmButton, DatePipe, List],
  template: `
    <h1>Account</h1>
    <nav class="line">
      <a routerLink="/account">Profile</a><a routerLink="/account/identities">Identities</a
      ><a routerLink="/account/sessions">Sessions</a>
    </nav>
    @if (s.me.data(); as me) {
      @switch (section) {
        @case ('identities') {
          <h2>Linked identities</h2>
          @for (i of me.identities; track i.id) {
            <div class="row">
              <strong>{{ i.forge }}/{{ i.username }}</strong
              ><span>{{ i.logged_in ? 'Connected' : 'Login expired' }}</span>
              <button hlmBtn variant="outline" [disabled]="me.identities.length <= 1" (click)="unlink(i)">
                Unlink
              </button>
            </div>
          }
          @if (me.identities.length <= 1) {
            <p>Link another identity before removing the last one.</p>
          }
          <h2>Link an identity</h2>
          @for (f of s.providers(); track f.host) {
            <button hlmBtn (click)="s.login(f.host, true)">Link with {{ f.host }}</button>
          }
        }
        @case ('sessions') {
          <div class="line">
            <h2>Sessions</h2>
            <button class="push" hlmBtn variant="outline" (click)="others()">Sign out everywhere else</button>
          </div>
          <fp-list [list]="list" [page]="sessions.data()" [error]="sessions.error()">
            @for (row of sessions.data()?.items; track row.id) {
              <div class="row">
                <strong
                  >{{ row.client }} {{ row.current ? '· Current' : ''
                  }}<small>Created {{ row.created_at | date: 'medium' }}</small></strong
                >
                <div>
                  Last used {{ row.last_used_at | date: 'medium'
                  }}<small>Expires {{ row.expires_at | date: 'medium' }}</small>
                </div>
                <button hlmBtn variant="outline" (click)="revoke(row)">Revoke</button>
              </div>
            }
          </fp-list>
        }
        @default {
          <section>
            <h2>{{ me.account.name }} · #{{ me.account.id }}</h2>
            <p>{{ me.account.role }} · Joined {{ me.account.created_at | date: 'medium' }}</p>
            @if (s.admin()) {
              <a routerLink="/admin/accounts">Rename in Accounts</a>
            }
          </section>
        }
      }
    }
  `,
})
class Account {
  readonly s = inject(State);
  readonly section = inject(ActivatedRoute).snapshot.routeConfig?.path;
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
