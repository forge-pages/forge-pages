import { Expiry } from '../core/expiry';
import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import { Component, computed, inject, input, linkedSignal, output, signal } from '@angular/core';
import { DatePipe } from '@angular/common';
import { form, pattern, required, validate } from '@angular/forms/signals';
import { applyServerErrors } from '../core/forms';
import { HlmButton } from '@spartan-ng/helm/button';
import { Wire } from '@shared/api/client';
import { Confirm } from '../core/confirm';
import { Secrets } from '../core/secrets';
import { Key, Server } from '../core/server';
import { TextField } from '../core/text-field';
import { listing, ListImports } from '../core/list';
import { Empty, ForgeLink, FormDialog, pullLabel, Status } from '../core/ui';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmCheckbox } from '@spartan-ng/helm/checkbox';
import { NgIcon } from '@ng-icons/core';

const scopes = ['production:read', 'production:deploy', 'preview:read', 'preview:deploy'];

// Removing the account that created a token revokes it, so its removal impact lists them.
function tokenChanges(project: string): Key[] {
  return [
    ['project', project, 'tokens'],
    ['accounts', 'impact'],
  ];
}

// How long a token is valid, in the largest unit that is exact: 90d, 12h, 90m.
export function lifetime(created: string, expires: string) {
  const seconds = Math.max(1, Math.round((Date.parse(expires) - Date.parse(created)) / 1000));
  for (const [unit, size] of [
    ['d', 86400],
    ['h', 3600],
    ['m', 60],
  ] as const)
    if (seconds % size === 0) return seconds / size + unit;
  return seconds + 's';
}

// Creates a token, or with `replaces` one like it; replacement does not revoke the original.
@Component({
  selector: 'fp-token-form',
  imports: [Expiry, FormDialog, HlmButton, HlmCheckbox, HlmFieldImports, TextField],
  template: `
    <fp-dialog
      [title]="replaces() ? 'Replace token #' + replaces()?.id : 'Create a project token'"
      [description]="
        replaces()
          ? 'Creates a new token with these settings. Move your pipeline to it, then revoke the old one.'
          : 'For pipelines without identity tokens, or for jobs that read protected sites.'
      "
      [pending]="server.pending()"
      (closed)="closed.emit()"
      (submitted)="create()"
    >
      <div hlmFieldGroup class="grid gap-4 sm:grid-cols-2">
        <fp-text-field class="sm:col-span-2" label="Description" [field]="fields.description" />
        <fp-text-field label="Expiry duration" placeholder="90d or never…" [field]="fields.expires"
          ><fp-expiry [duration]="model().expires"
        /></fp-text-field>
        <fp-text-field label="Restrict to PR (optional)" inputmode="numeric" [field]="fields.preview">
          @if (model().preview) {
            <p hlmFieldDescription>Restricted to this preview. Production scopes do not apply.</p>
          }
        </fp-text-field>
        <fieldset hlmFieldSet class="sm:col-span-2">
          <legend hlmFieldLegend variant="label" data-variant="label">Scopes</legend>
          @for (group of ['production', 'preview']; track group) {
            <div class="flex flex-wrap items-center gap-x-6 gap-y-2">
              <span class="text-muted-foreground w-24 text-xs capitalize" aria-hidden="true">{{ group }}</span>
              @for (grant of ['read', 'deploy']; track grant) {
                <div hlmField orientation="horizontal" class="w-auto">
                  <hlm-checkbox
                    [inputId]="'scope-' + group + '-' + grant"
                    [checked]="model().scopes.includes(group + ':' + grant)"
                    [disabled]="group === 'production' && !!model().preview"
                    (checkedChange)="toggle(group + ':' + grant)"
                  />
                  <label hlmFieldLabel class="font-normal" [for]="'scope-' + group + '-' + grant"
                    ><span class="sr-only">{{ group }} </span>{{ grant }}</label
                  >
                </div>
              }
            </div>
          }
          @if (!allowed().length) {
            <hlm-field-error forceShow>Choose at least one scope.</hlm-field-error>
          }
          <p hlmFieldDescription>
            Preview deploy also allows deleting previews.
            @if (model().preview) {
              A token for one PR can't reach production.
            }
          </p>
        </fieldset>
      </div>
      <button actions hlmBtn type="submit" [disabled]="fields().invalid()">Create token</button>
    </fp-dialog>
  `,
})
class TokenForm {
  private readonly secrets = inject(Secrets);
  readonly server = inject(Server);
  readonly project = input.required<string>();
  readonly replaces = input<Wire['ProjectToken']>();
  readonly closed = output();
  readonly model = linkedSignal(() => {
    const t = this.replaces();
    return {
      description: t?.description ?? '',
      preview: t?.preview?.toString() ?? '',
      scopes: t?.scopes ?? ['preview:deploy'],
      expires: !t ? '90d' : t.expires_at ? lifetime(t.created_at, t.expires_at) : 'never',
    };
  });
  // A token for one preview can't reach production.
  readonly allowed = computed(() =>
    this.model().scopes.filter((scope) => !this.model().preview || scope.startsWith('preview:')),
  );
  readonly fields = form(this.model, (p) => {
    required(p.expires, { message: 'Enter a duration such as 90d, or never.' });
    pattern(p.preview, /^([1-9]\d{0,9})?$/, { message: 'Enter a pull or merge request number.' });
    validate(p.scopes, () =>
      this.allowed().length ? undefined : { kind: 'required', message: 'Choose at least one scope.' },
    );
  });
  toggle(scope: string) {
    this.model.update((m) => ({
      ...m,
      scopes: scopes.filter((s) => m.scopes.includes(s) !== (s === scope)),
    }));
  }
  create() {
    const v = this.model();
    void this.server.write(
      this.server.api.post('/api/v1/projects/{p}/tokens', {
        params: { path: { p: this.project() } },
        body: { ...v, preview: Number(v.preview) || undefined, scopes: this.allowed() },
      }),
      {
        changes: tokenChanges(this.project()),
        done: ({ token }) => {
          if (token)
            this.secrets.show([
              {
                label: 'Project token',
                value: token,
                note: this.replaces()
                  ? 'Move the pipeline to this token, then revoke token #' +
                    this.replaces()?.id +
                    '. Creating this token does not revoke the old token.'
                  : undefined,
              },
            ]);
          this.closed.emit();
        },
        toFields: (e) =>
          applyServerErrors(e, { invalid_expiry: this.fields.expires, invalid_preview: this.fields.preview }),
      },
    );
  }
}

// Data table of project tokens (SimUI data table); creating and replacing open a dialog.
// i(lucideKeyRound)
@Component({
  selector: 'fp-tokens',
  imports: [
    HlmButton,
    Expiry,
    HlmDropdownMenuImports,
    HlmTableImports,
    ListImports,
    DatePipe,
    Empty,
    ForgeLink,
    Status,
    NgIcon,
    TokenForm,
  ],
  host: { class: 'block min-w-0' },
  template: `
    <fp-list [list]="list" [page]="tokens.data()" [error]="tokens.error()" placeholder="Search tokens…">
      <button actions hlmBtn class="sm:ms-auto" (click)="editing.set('new')">
        <ng-icon name="lucidePlus" aria-hidden="true" />New token
      </button>
      @if (tokens.data()?.items?.length) {
        <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
          <table hlmTable>
            <thead hlmTHead>
              <tr hlmTr>
                <th hlmTh fpSort="description" [list]="list" class="ps-3">Token</th>
                <th hlmTh scope="col">Scopes</th>
                <th hlmTh fpSort="created_at" [list]="list">Created</th>
                <th hlmTh scope="col">Expires</th>
                <th hlmTh scope="col">Last used</th>
                <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody hlmTBody>
              @for (t of tokens.data()?.items; track t.id) {
                <tr hlmTr>
                  <td hlmTd class="ps-3">
                    <div class="grid">
                      <span class="font-medium">{{ t.description || 'Token' }}</span>
                      <span class="text-muted-foreground">#{{ t.id }}</span>
                    </div>
                  </td>
                  <td hlmTd data-label="Scopes">
                    <div class="flex flex-wrap gap-1">
                      @for (scope of t.scopes; track scope) {
                        <fp-status [value]="scope" />
                      }
                      @if (t.preview) {
                        @let pull = pullLabel(t.preview);
                        <fp-forge-link
                          [forge]="t.repo.split('/')[0]"
                          [url]="t.pull_request_url"
                          [text]="pull.text"
                          [icon]="pull.icon"
                        />
                      }
                    </div>
                  </td>
                  <td hlmTd data-label="Created" class="tabular-nums">{{ t.created_at | date }}</td>
                  <td hlmTd data-label="Expires" class="tabular-nums">
                    {{ t.expires_at ? (t.expires_at | date) : 'Never' }}<fp-expiry [expires]="t.expires_at" />
                  </td>
                  <td hlmTd data-label="Last used" class="tabular-nums">
                    {{ t.last_used_at ? (t.last_used_at | date) : 'Never' }}
                  </td>
                  <td hlmTd class="pe-3">
                    <div class="flex justify-end gap-2">
                      <button hlmBtn variant="outline" size="sm" (click)="editing.set(t)">Replace</button>
                      @if (t.capabilities.delete) {
                        <button
                          hlmBtn
                          size="icon-sm"
                          variant="ghost"
                          align="end"
                          [hlmDropdownMenuTrigger]="more"
                          [attr.aria-label]="'Actions for token ' + t.id"
                        >
                          <ng-icon name="lucideEllipsis" aria-hidden="true" /></button
                        ><ng-template #more
                          ><div hlmDropdownMenu>
                            <button hlmDropdownMenuItem variant="destructive" (triggered)="revoke(t)">Revoke</button>
                          </div></ng-template
                        >
                      }
                    </div>
                  </td>
                </tr>
              }
            </tbody>
          </table>
        </div>
      } @else {
        <fp-empty icon="lucideKeyRound" title="No project tokens"
          >Create a token for pipelines that deploy without OIDC, or to read protected sites from automation.</fp-empty
        >
      }
    </fp-list>
    @if (editing(); as token) {
      <fp-token-form
        [project]="project()"
        [replaces]="token === 'new' ? undefined : token"
        (closed)="editing.set(undefined)"
      />
    }
  `,
})
export class Tokens {
  private readonly confirm = inject(Confirm);
  private readonly server = inject(Server);
  readonly pullLabel = pullLabel;
  readonly project = input.required<string>();
  readonly list = listing(['created_at', 'description']);
  readonly tokens = this.server.query(
    () => ['project', this.project(), 'tokens', this.list.query()],
    () =>
      this.server.api.get('/api/v1/projects/{p}/tokens', {
        params: { path: { p: this.project() }, query: this.list.query() },
      }),
  );
  readonly editing = signal<Wire['ProjectToken'] | 'new' | undefined>(undefined);
  async revoke(t: Wire['ProjectToken']) {
    if (
      await this.confirm.ask(
        'Revoke token',
        'Revoke token #' + t.id + ' of ' + this.project() + '?',
        'Pipelines using this token will stop working.',
        { danger: true },
      )
    )
      void this.server.write(this.server.api.delete('/api/v1/tokens/{id}', { params: { path: { id: t.id } } }), {
        changes: tokenChanges(this.project()),
        done: () => 'Revoked token #' + t.id + '.',
      });
  }
}
