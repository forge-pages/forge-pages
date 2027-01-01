import { Expiry } from '../core/expiry';
import { Component, inject, output, signal } from '@angular/core';
import { DatePipe } from '@angular/common';
import { form, required } from '@angular/forms/signals';
import { NgIcon } from '@ng-icons/core';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCheckbox } from '@spartan-ng/helm/checkbox';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { applyServerErrors } from '../core/forms';
import { Select } from '../core/select';
import { oneOf, listing, ListImports } from '../core/list';
import { Confirm } from '../core/confirm';
import { type Secret, Secrets } from '../core/secrets';
import { Server } from '../core/server';
import { TextField } from '../core/text-field';
import { Empty, FormDialog, PageHeader, Status } from '../core/ui';

@Component({
  selector: 'fp-invite-form',
  imports: [Expiry, FormDialog, HlmButton, HlmCheckbox, HlmFieldImports, TextField],
  template: `
    <fp-dialog
      title="Create an invite"
      description="The code works once and is shown once. Share it privately."
      [pending]="server.pending()"
      (closed)="closed.emit()"
      (submitted)="create()"
    >
      <fp-text-field label="Expires in" placeholder="7d" [field]="fields.expires"
        ><fp-expiry [duration]="model().expires"
      /></fp-text-field>
      <div hlmField orientation="horizontal">
        <hlm-checkbox
          inputId="invite-admin"
          [checked]="model().admin"
          (checkedChange)="fields.admin().value.set($event)"
        />
        <label hlmFieldLabel for="invite-admin">Make them an admin</label>
      </div>
      <p>Role {{ model().admin ? 'Administrator' : 'Member' }}</p>
      <button actions hlmBtn type="submit" [disabled]="fields().invalid()">Create invite</button>
    </fp-dialog>
  `,
})
class InviteForm {
  private readonly confirm = inject(Confirm);
  private readonly secrets = inject(Secrets);
  readonly server = inject(Server);
  readonly closed = output();
  readonly model = signal({ admin: false, expires: '7d' });
  readonly fields = form(this.model, (p) => required(p.expires, { message: 'Enter a duration such as 7d.' }));
  async create() {
    if (
      this.model().admin &&
      !(await this.confirm.ask(
        'Invite admin',
        'Invite an admin?',
        'Admins manage every account, invite and project on this server.',
      ))
    )
      return;
    void this.server.write(this.server.api.post('/api/v1/invites', { body: this.model() }), {
      changes: [['invites']],
      done: ({ code, browser_url }) => {
        this.closed.emit();
        if (!code) return;
        const secrets: Secret[] = [
          { label: 'Invite code', value: code },
          { label: 'CLI command', value: this.server.loginCommand() + ' --invite ' + code },
        ];
        if (browser_url) secrets.push({ label: 'Browser link', value: browser_url });
        this.secrets.show(secrets);
      },
      toFields: (e) => applyServerErrors(e, { invalid_expiry: this.fields.expires }),
    });
  }
}

// SimUI page header + data table; creating an invite opens a dialog.
// i(lucideMailPlus)
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [Select, HlmButton, HlmTableImports, DatePipe, ListImports, InviteForm, Empty, PageHeader, Status, NgIcon],
  template: `
    <fp-page-header title="Invites">
      <p description>One-time codes that let a teammate create an account.</p>
      <button actions hlmBtn (click)="creating.set(true)">
        <ng-icon name="lucidePlus" aria-hidden="true" />Create invite
      </button>
    </fp-page-header>
    <fp-list [list]="list" [page]="invites.data()" [error]="invites.error()" placeholder="Search invites…"
      ><fp-select
        filters
        hideLabel
        label="Status"
        [options]="[
          { label: 'All statuses', value: '' },
          { label: 'Open', value: 'open' },
          { label: 'Redeemed', value: 'redeemed' },
          { label: 'Expired', value: 'expired' },
        ]"
        [value]="list.query().status ?? ''"
        (valueChange)="list.change('status', $event)"
      />
      @if (invites.data()?.items?.length) {
        <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
          <table hlmTable>
            <thead hlmTHead>
              <tr hlmTr>
                <th hlmTh fpSort="id" [list]="list" class="ps-3">Invite</th>
                <th hlmTh scope="col">Role</th>
                <th hlmTh scope="col">Status</th>
                <th hlmTh scope="col">Created by</th>
                <th hlmTh fpSort="expires_at" [list]="list">Expires</th>
                <th hlmTh scope="col">Redeemed</th>
                <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody hlmTBody>
              @for (i of invites.data()?.items; track i.id) {
                <tr hlmTr>
                  <td hlmTd class="ps-3 font-medium">#{{ i.id }}</td>
                  <td hlmTd data-label="Role"><fp-status [value]="i.role" /></td>
                  <td hlmTd data-label="Status"><fp-status [value]="i.status" /></td>
                  <td hlmTd data-label="Created by">
                    {{ i.created_by_name }} <span class="text-muted-foreground">#{{ i.created_by }}</span>
                  </td>
                  <td hlmTd data-label="Expires" class="tabular-nums">{{ i.expires_at | date }}</td>
                  <td hlmTd data-label="Redeemed" class="tabular-nums">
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
  private readonly confirm = inject(Confirm);
  private readonly server = inject(Server);
  readonly creating = signal(false);
  readonly list = listing(['id', 'expires_at'], { status: oneOf('open', 'redeemed', 'expired') });
  readonly invites = this.server.query(
    () => ['invites', this.list.query()],
    () => this.server.api.get('/api/v1/invites', { params: { query: this.list.query() } }),
  );
  async revoke(id: number) {
    if (
      await this.confirm.ask('Revoke invite', 'Revoke invite #' + id + '?', 'This code will stop working.', {
        danger: true,
      })
    )
      void this.server.write(this.server.api.delete('/api/v1/invites/{id}', { params: { path: { id } } }), {
        changes: [['invites']],
        done: () => 'Revoked invite #' + id + '.',
      });
  }
}
