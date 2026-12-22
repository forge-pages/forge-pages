import { Component, inject, output, signal } from '@angular/core';
import { DatePipe } from '@angular/common';
import { FormField, form, required } from '@angular/forms/signals';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucidePlus } from '@ng-icons/lucide';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCheckbox } from '@spartan-ng/helm/checkbox';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInput } from '@spartan-ng/helm/input';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { applyServerErrors, Fields, fieldId } from '../core/forms';
import { listing, ListImports } from '../core/list';
import { State } from '../core/state';
import { Empty, FormDialog, PageHeader, Status } from '../core/ui';

@Component({
  selector: 'fp-invite-form',
  imports: [Fields, FormDialog, FormField, HlmButton, HlmCheckbox, HlmFieldImports, HlmInput],
  template: `
    <fp-dialog
      title="Create an invite"
      description="The code works once and is shown once. Share it privately."
      [pending]="s.pending()"
      (closed)="closed.emit()"
      (submitted)="create()"
    >
      <div hlmField>
        <label hlmFieldLabel [for]="ids.expires + '-input'">Expires in</label>
        <input
          hlmInput
          autocomplete="off"
          placeholder="7d"
          [id]="ids.expires + '-input'"
          [formField]="fields.expires"
          [fpInvalid]="fields.expires"
          [fpInvalidId]="ids.expires"
        />
        <fp-error [field]="fields.expires" [id]="ids.expires" />
      </div>
      <div hlmField orientation="horizontal">
        <hlm-checkbox
          inputId="invite-admin"
          [checked]="model().admin"
          (checkedChange)="fields.admin().value.set($event)"
        />
        <label hlmFieldLabel for="invite-admin">Make them an admin</label>
      </div>
      <button actions hlmBtn type="submit" [disabled]="fields().invalid()">Create invite</button>
    </fp-dialog>
  `,
})
class InviteForm {
  readonly s = inject(State);
  readonly closed = output();
  readonly model = signal({ admin: false, expires: '7d' });
  readonly fields = form(this.model, (p) => required(p.expires, { message: 'Enter a duration such as 7d.' }));
  readonly ids = { expires: fieldId('invite-expires') };
  async create() {
    if (
      this.model().admin &&
      !(await this.s.confirm('Invite an admin?', 'Admins manage every account, invite and project on this server.'))
    )
      return;
    void this.s.write(
      this.s.api.post('/api/v1/invites', { body: this.model() }),
      (i) => {
        this.closed.emit();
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
}

// SimUI page header + data table; creating an invite opens a dialog.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [HlmButton, HlmTableImports, DatePipe, ListImports, InviteForm, Empty, PageHeader, Status, NgIcon],
  providers: [provideIcons({ lucidePlus })],
  template: `
    <fp-page-header title="Invites">
      <p description>One-time codes that let a teammate create an account.</p>
      <button actions hlmBtn (click)="creating.set(true)">
        <ng-icon name="lucidePlus" aria-hidden="true" />Create invite
      </button>
    </fp-page-header>
    <fp-list [list]="list" [page]="invites.data()" [error]="invites.error()" placeholder="Search invites…">
      @if (invites.data()?.items?.length) {
        <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
          <table hlmTable>
            <thead hlmTHead>
              <tr hlmTr>
                <th hlmTh fpSort="id" [list]="list" class="ps-3">Invite</th>
                <th hlmTh scope="col">Role</th>
                <th hlmTh scope="col">Status</th>
                <th hlmTh scope="col" class="max-md:hidden">Created by</th>
                <th hlmTh fpSort="expires_at" [list]="list">Expires</th>
                <th hlmTh scope="col" class="max-md:hidden">Redeemed</th>
                <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody hlmTBody>
              @for (i of invites.data()?.items; track i.id) {
                <tr hlmTr>
                  <td hlmTd class="ps-3 font-medium">#{{ i.id }}</td>
                  <td hlmTd><fp-status [value]="i.role" /></td>
                  <td hlmTd><fp-status [value]="i.status" /></td>
                  <td hlmTd class="max-md:hidden">
                    {{ i.created_by_name }} <span class="text-muted-foreground">#{{ i.created_by }}</span>
                  </td>
                  <td hlmTd class="tabular-nums">{{ i.expires_at | date }}</td>
                  <td hlmTd class="tabular-nums max-md:hidden">
                    @if (i.redeemed_at) {
                      <div class="grid">
                        {{ i.redeemed_by_name }}
                        <span class="text-muted-foreground">{{ i.redeemed_at | date }}</span>
                      </div>
                    } @else {
                      <span class="text-muted-foreground">Not yet</span>
                    }
                  </td>
                  <td hlmTd class="pe-3 text-end">
                    @if (i.status === 'open') {
                      <button hlmBtn variant="outline" size="sm" (click)="revoke(i.id)">Revoke</button>
                    }
                  </td>
                </tr>
              }
            </tbody>
          </table>
        </div>
      } @else {
        <fp-empty icon="lucideMailPlus" title="No invites yet"
          >Create an invite so a teammate can sign in. Each code works once.
          <button actions hlmBtn (click)="creating.set(true)">
            <ng-icon name="lucidePlus" aria-hidden="true" />Create invite
          </button>
        </fp-empty>
      }
    </fp-list>
    @if (creating()) {
      <fp-invite-form (closed)="creating.set(false)" />
    }
  `,
})
export class Invites {
  readonly s = inject(State);
  readonly creating = signal(false);
  readonly list = listing(['id', 'expires_at']);
  readonly invites = this.s.query(
    () => ['invites', this.list.query()],
    () => this.s.api.get('/api/v1/invites', { params: { query: this.list.query() } }),
  );
  async revoke(id: number) {
    if (await this.s.confirm('Revoke invite #' + id + '?', 'This code will stop working.', { danger: true }))
      void this.s.write(
        this.s.api.delete('/api/v1/invites/{id}', { params: { path: { id } } }),
        () => 'Revoked invite #' + id + '.',
      );
  }
}
