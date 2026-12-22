import { Component, computed, inject, input, linkedSignal, output, signal } from '@angular/core';
import { DatePipe } from '@angular/common';
import { FormField, form, pattern, required, validate } from '@angular/forms/signals';
import { applyServerErrors, Fields, fieldId } from '../core/forms';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { Wire } from '@shared/api/client';
import { State } from '../core/state';
import { listing, ListImports } from '../core/list';
import { Empty, FormDialog, Status } from '../core/ui';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmCheckbox } from '@spartan-ng/helm/checkbox';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucidePlus } from '@ng-icons/lucide';

const scopes = ['production:read', 'production:deploy', 'preview:read', 'preview:deploy'];

// Creates a token, or with `replaces` one like it; the old one keeps working until it is revoked.
@Component({
  selector: 'fp-token-form',
  imports: [Fields, FormDialog, FormField, HlmButton, HlmCheckbox, HlmFieldImports, HlmInput],
  template: `
    <fp-dialog
      [title]="replaces() ? 'Replace token #' + replaces()?.id : 'Create a project token'"
      [description]="
        replaces()
          ? 'Creates a new token with these settings. Move your pipeline to it, then revoke the old one.'
          : 'For pipelines without identity tokens, or for jobs that read protected sites.'
      "
      [pending]="s.pending()"
      (closed)="closed.emit()"
      (submitted)="create()"
    >
      <div hlmFieldGroup class="grid gap-4 sm:grid-cols-2">
        <div hlmField class="sm:col-span-2">
          <label hlmFieldLabel for="token-description">Description</label>
          <input hlmInput id="token-description" autocomplete="off" [formField]="fields.description" />
        </div>
        <div hlmField>
          <label hlmFieldLabel [for]="ids.expires + '-input'">Expiry duration</label>
          <input
            hlmInput
            placeholder="90d or never…"
            autocomplete="off"
            [id]="ids.expires + '-input'"
            [formField]="fields.expires"
            [fpInvalid]="fields.expires"
            [fpInvalidId]="ids.expires"
          />
          <fp-error [field]="fields.expires" [id]="ids.expires" />
        </div>
        <div hlmField>
          <label hlmFieldLabel [for]="ids.preview + '-input'">Restrict to PR (optional)</label>
          <input
            hlmInput
            inputmode="numeric"
            autocomplete="off"
            [id]="ids.preview + '-input'"
            [formField]="fields.preview"
            [fpInvalid]="fields.preview"
            [fpInvalidId]="ids.preview"
          />
          <fp-error [field]="fields.preview" [id]="ids.preview" />
        </div>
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
  readonly s = inject(State);
  readonly project = input.required<string>();
  readonly replaces = input<Wire['ProjectToken']>();
  readonly closed = output();
  readonly model = linkedSignal(() => {
    const t = this.replaces();
    return {
      description: t?.description ?? '',
      preview: t?.preview?.toString() ?? '',
      scopes: t?.scopes ?? ['preview:deploy'],
      expires: !t
        ? '90d'
        : t.expires_at
          ? Math.max(1, Math.round((Date.parse(t.expires_at) - Date.parse(t.created_at)) / 86400000)) + 'd'
          : 'never',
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
  readonly ids = { expires: fieldId('expires'), preview: fieldId('preview') };
  toggle(scope: string) {
    this.model.update((m) => ({
      ...m,
      scopes: scopes.filter((s) => m.scopes.includes(s) !== (s === scope)),
    }));
  }
  create() {
    const v = this.model();
    void this.s.write(
      this.s.api.post('/api/v1/projects/{p}/tokens', {
        params: { path: { p: this.project() } },
        body: { ...v, preview: Number(v.preview) || undefined, scopes: this.allowed() },
      }),
      (t) => {
        if (t.token) this.s.secrets.set([['Project token', t.token]]);
        this.closed.emit();
      },
      (e) =>
        applyServerErrors(e, {
          invalid_expiry: this.fields.expires,
          invalid_preview: this.fields.preview,
        }),
    );
  }
}

// Data table of project tokens (SimUI data table); creating and replacing open a dialog.
@Component({
  selector: 'fp-tokens',
  imports: [HlmButton, HlmTableImports, ListImports, DatePipe, Empty, Status, NgIcon, TokenForm],
  providers: [provideIcons({ lucidePlus })],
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
                <th hlmTh fpSort="created_at" [list]="list" class="max-md:hidden">Created</th>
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
                  <td hlmTd>
                    <div class="flex flex-wrap gap-1">
                      @for (scope of t.scopes; track scope) {
                        <fp-status [value]="scope" />
                      }
                      @if (t.preview) {
                        <fp-status [value]="'PR ' + t.preview" />
                      }
                    </div>
                  </td>
                  <td hlmTd class="tabular-nums max-md:hidden">{{ t.created_at | date }}</td>
                  <td hlmTd class="tabular-nums">
                    {{ t.expires_at ? (t.expires_at | date) : 'Never' }}
                  </td>
                  <td hlmTd class="tabular-nums">
                    {{ t.last_used_at ? (t.last_used_at | date) : 'Never' }}
                  </td>
                  <td hlmTd class="pe-3">
                    <div class="flex justify-end gap-2">
                      <button hlmBtn variant="outline" size="sm" (click)="editing.set(t)">Replace</button>
                      @if (t.capabilities?.delete) {
                        <button hlmBtn variant="destructive" size="sm" (click)="revoke(t)">Revoke</button>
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
  readonly s = inject(State);
  readonly project = input.required<string>();
  readonly list = listing(['created_at', 'description']);
  readonly tokens = this.s.query(
    () => ['tokens', this.project(), this.list.query()],
    () =>
      this.s.api.get('/api/v1/projects/{p}/tokens', {
        params: { path: { p: this.project() }, query: this.list.query() },
      }),
  );
  readonly editing = signal<Wire['ProjectToken'] | 'new' | undefined>(undefined);
  async revoke(t: Wire['ProjectToken']) {
    if (
      await this.s.confirm(
        'Revoke token #' + t.id + ' of ' + this.project() + '?',
        'Pipelines using this token will stop working.',
        { danger: true },
      )
    )
      void this.s.write(
        this.s.api.delete('/api/v1/tokens/{id}', { params: { path: { id: t.id } } }),
        () => 'Revoked token #' + t.id + '.',
      );
  }
}
