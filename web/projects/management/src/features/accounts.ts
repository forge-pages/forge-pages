import { Component, inject, input, linkedSignal, output, signal } from '@angular/core';
import { DatePipe } from '@angular/common';
import { FormField, form, validate } from '@angular/forms/signals';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideEllipsis,
  lucideLogOut,
  lucidePencil,
  lucideShieldMinus,
  lucideShieldPlus,
  lucideUserMinus,
} from '@ng-icons/lucide';
import { HlmAvatarImports } from '@spartan-ng/helm/avatar';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInput } from '@spartan-ng/helm/input';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { Wire } from '@shared/api/client';
import { applyServerErrors, Fields, fieldId } from '../core/forms';
import { listing, ListImports, Pager, type Paging } from '../core/list';
import { State, message } from '../core/state';
import { Alert, FormDialog, PageHeader, Status, initials } from '../core/ui';

@Component({
  selector: 'fp-rename',
  imports: [FormDialog, HlmButton, HlmInput, HlmFieldImports, FormField, Fields],
  template: `
    <fp-dialog
      [title]="'Rename ' + account().name + ' #' + account().id"
      description="The name other people on this server see. Forge identities keep their own."
      [pending]="s.pending()"
      (closed)="closed.emit()"
      (submitted)="rename()"
    >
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
      <button actions hlmBtn type="submit" [disabled]="fields().invalid()">Save name</button>
    </fp-dialog>
  `,
})
class Rename {
  readonly s = inject(State);
  readonly account = input.required<Wire['User']>();
  readonly closed = output();
  readonly model = linkedSignal(() => ({ name: this.account().name }));
  readonly fields = form(this.model, (p) =>
    validate(p.name, ({ value }) => (value().trim() ? undefined : { kind: 'required', message: 'Enter a name.' })),
  );
  readonly id = fieldId('account-name');
  rename() {
    void this.s.write(
      this.s.api.patch('/api/v1/users/{id}', {
        params: { path: { id: this.account().id } },
        body: { name: this.model().name.trim() },
      }),
      (v) => {
        this.closed.emit();
        void this.s.init();
        return 'Renamed to ' + v.name + '.';
      },
      (e) => applyServerErrors(e, { invalid_name: this.fields.name }),
    );
  }
}

// SimUI page header + data table with avatars and a row overflow menu.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    ListImports,
    Pager,
    HlmButton,
    HlmTableImports,
    HlmAvatarImports,
    DatePipe,
    Rename,
    NgIcon,
    HlmDropdownMenuImports,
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
      lucideUserMinus,
    }),
  ],
  template: `
    <fp-page-header title="Accounts">
      <p description>Everyone who can sign in, their linked identities and personal namespaces.</p>
    </fp-page-header>
    @if (s.me.data()?.admins === 1) {
      <fp-alert tone="info"
        >This server has one admin. Promote a second one so losing an account can't lock you out.</fp-alert
      >
    }
    <fp-list [list]="list" [page]="accounts.data()" [error]="accounts.error()" placeholder="Search accounts…">
      <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
        <table hlmTable>
          <thead hlmTHead>
            <tr hlmTr>
              <th hlmTh fpSort="name" [list]="list" class="ps-3">Account</th>
              <th hlmTh scope="col">Role</th>
              <th hlmTh scope="col">Identities</th>
              <th hlmTh scope="col" class="max-md:hidden">Personal namespaces</th>
              <th hlmTh fpSort="created_at" [list]="list" class="max-md:hidden">Joined</th>
              <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody hlmTBody>
            @for (a of accounts.data()?.items; track a.id) {
              <tr hlmTr>
                <td hlmTd class="ps-3 align-top">
                  <div class="flex items-center gap-2.5">
                    <span hlmAvatar class="size-7" aria-hidden="true"
                      ><span hlmAvatarFallback class="text-[10px]">{{ initials(a.name) }}</span></span
                    >
                    <div class="grid">
                      <span class="font-medium">{{ a.name }}</span>
                      <span class="text-muted-foreground">#{{ a.id }}</span>
                    </div>
                  </div>
                </td>
                <td hlmTd><fp-status [value]="a.role" /></td>
                <td hlmTd>
                  @for (i of a.identities; track i.id) {
                    <span class="block" translate="no">{{ i.forge }}/{{ i.username }}</span>
                  }
                </td>
                <td hlmTd class="max-md:hidden">
                  @for (n of a.personal_namespaces; track n) {
                    <span class="block" translate="no">{{ n }}</span>
                  } @empty {
                    <span class="text-muted-foreground">None</span>
                  }
                </td>
                <td hlmTd class="tabular-nums max-md:hidden">{{ a.created_at | date }}</td>
                <td hlmTd class="pe-3 text-end">
                  <button
                    hlmBtn
                    variant="ghost"
                    size="icon-sm"
                    align="end"
                    [hlmDropdownMenuTrigger]="more"
                    [attr.aria-label]="'Actions for ' + a.name"
                  >
                    <ng-icon name="lucideEllipsis" aria-hidden="true" />
                  </button>
                  <ng-template #more>
                    <div hlmDropdownMenu class="min-w-48">
                      <button hlmDropdownMenuItem (triggered)="editing.set(a)">
                        <ng-icon name="lucidePencil" aria-hidden="true" />Rename
                      </button>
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
                            (triggered)="page.set({ page: 1 }); review.set(review() === a.id ? 0 : a.id)"
                          >
                            <ng-icon name="lucideUserMinus" aria-hidden="true" />
                            {{ review() === a.id ? 'Hide removal review' : 'Review removal' }}
                          </button>
                        }
                      }
                    </div>
                  </ng-template>
                </td>
              </tr>
              @if (review() === a.id) {
                <tr hlmTr data-detail class="bg-muted/50 hover:bg-muted/50">
                  <td hlmTd colspan="6" class="px-3 py-4 whitespace-normal">
                    <div class="grid max-w-2xl gap-3">
                      <h3 class="text-sm font-medium">Removal impact for {{ a.name }}</h3>
                      <p class="text-muted-foreground">
                        Tokens and sessions are revoked. Personal namespaces can be disabled and groups orphaned.
                      </p>
                      @if (impact.error()) {
                        <fp-alert tone="error">{{ message(impact.error()) }}</fp-alert>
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
                        <fp-pager
                          local
                          compact
                          label="Removal impact pages"
                          [data]="result"
                          (pick)="page.set($event)"
                        />
                        <button hlmBtn variant="destructive" size="sm" class="justify-self-end" (click)="remove(a)">
                          Remove account
                        </button>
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
    @if (editing(); as account) {
      <fp-rename [account]="account" (closed)="editing.set(undefined)" />
    }
  `,
})
export class Accounts {
  readonly s = inject(State);
  readonly initials = initials;
  readonly editing = signal<Wire['User'] | undefined>(undefined);
  readonly list = listing(['name', 'created_at']);
  readonly accounts = this.s.query(
    () => ['users', this.list.query()],
    () => this.s.api.get('/api/v1/users', { params: { query: this.list.query() } }),
  );
  readonly review = signal(0);
  readonly page = signal<Paging>({ page: 1 });
  readonly message = message;
  readonly impact = this.s.query(
    () => ['impact', this.review(), this.page()],
    () =>
      this.s.api.get('/api/v1/users/{id}/impact', {
        params: { path: { id: this.review() }, query: this.page() },
      }),
    () => !!this.review(),
  );
  last(a: Wire['User']) {
    return a.role === 'admin' && this.s.me.data()?.admins === 1;
  }
  async role(a: Wire['User']) {
    const role = a.role === 'admin' ? 'member' : 'admin';
    if (
      await this.s.confirm(
        role === 'admin'
          ? 'Promote ' + a.name + ' #' + a.id + ' to admin?'
          : 'Demote ' + a.name + ' #' + a.id + ' to member?',
        role === 'admin'
          ? 'Admins manage every account, invite and project on this server.'
          : 'They keep access only to projects their identities can reach.',
      )
    )
      void this.s.write(
        this.s.api.patch('/api/v1/users/{id}', { params: { path: { id: a.id } }, body: { role } }),
        () => {
          if (a.id === this.s.account()?.id) location.replace('/account');
          return a.name + (role === 'admin' ? ' is an admin now.' : ' is a member now.');
        },
      );
  }
  async revoke(a: Wire['User']) {
    if (await this.s.confirm('Sign out ' + a.name + ' #' + a.id + '?', 'All browser and CLI sessions will end.'))
      void this.s.write(
        this.s.api.delete('/api/v1/users/{id}/sessions', { params: { path: { id: a.id } } }),
        () => 'Signed out ' + a.name + '.',
      );
  }
  async remove(a: Wire['User']) {
    if (
      await this.s.confirm(
        'Remove ' + a.name + ' #' + a.id + '?',
        'This permanently removes the account and revokes its tokens.',
        { name: a.name },
      )
    )
      void this.s.write(this.s.api.delete('/api/v1/users/{id}', { params: { path: { id: a.id } } }), () => {
        this.review.set(0);
        return 'Removed ' + a.name + '.';
      });
  }
}
