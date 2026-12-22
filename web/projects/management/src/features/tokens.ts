import { Component, inject, input, signal } from '@angular/core';
import { DatePipe } from '@angular/common';
import { FormField, form, pattern, required } from '@angular/forms/signals';
import { applyServerErrors, Fields, fieldId } from '../core/forms';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { Wire } from '@shared/api/client';
import { State } from '../core/state';
import { List, listing } from '../core/list';
import { Empty, Status } from '../core/ui';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmCheckbox } from '@spartan-ng/helm/checkbox';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideBan, lucidePlus, lucideRepeat } from '@ng-icons/lucide';
// Data table of tokens plus the create/replace form card (SimUI data table + settings form section).
@Component({
  selector: 'fp-tokens',
  imports: [
    HlmButton,
    HlmInput,
    HlmTableImports,
    HlmCardImports,
    HlmFieldImports,
    HlmCheckbox,
    FormField,
    List,
    DatePipe,
    Fields,
    Empty,
    Status,
    NgIcon,
  ],
  providers: [provideIcons({ lucidePlus, lucideRepeat, lucideBan })],
  host: { class: 'grid gap-5' },
  template: `
    <fp-list [list]="list" [page]="tokens.data()" [error]="tokens.error()">
      @if (tokens.data()?.items?.length) {
        <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
          <table hlmTable>
            <thead hlmTHead>
              <tr hlmTr>
                <th hlmTh scope="col" class="ps-3">Token</th>
                <th hlmTh scope="col">Scopes</th>
                <th hlmTh scope="col">Created</th>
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
                  <td hlmTd class="tabular-nums">{{ t.created_at | date: 'medium' }}</td>
                  <td hlmTd class="tabular-nums">
                    {{ t.expires_at ? (t.expires_at | date: 'medium') : 'Never' }}
                  </td>
                  <td hlmTd class="tabular-nums">
                    {{ t.last_used_at ? (t.last_used_at | date: 'medium') : 'Never' }}
                  </td>
                  <td hlmTd class="pe-3">
                    <div class="flex justify-end gap-2">
                      <button hlmBtn variant="outline" size="sm" (click)="replace(t)">
                        <ng-icon name="lucideRepeat" aria-hidden="true" />Replace
                      </button>
                      @if (t.capabilities?.delete) {
                        <button hlmBtn variant="destructive" size="sm" (click)="revoke(t)">
                          <ng-icon name="lucideBan" aria-hidden="true" />Revoke
                        </button>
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
    <section hlmCard>
      <div hlmCardHeader>
        <h2 hlmCardTitle>{{ old() ? 'Replace token #' + old() : 'Create token' }}</h2>
        <p hlmCardDescription>
          Preview deploy includes deletion. When replacing, migrate your pipeline before revoking the old token.
        </p>
      </div>
      <div hlmCardContent>
        <div hlmFieldGroup class="grid max-w-3xl gap-5 sm:grid-cols-2">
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
                      [checked]="scopes().includes(group + ':' + grant)"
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
          </fieldset>
        </div>
      </div>
      <div hlmCardFooter class="justify-end">
        <button hlmBtn [disabled]="!allowed().length || fields().invalid()" (click)="create()">
          @if (old()) {
            <ng-icon name="lucideRepeat" aria-hidden="true" />
          } @else {
            <ng-icon name="lucidePlus" aria-hidden="true" />
          }
          Create token
        </button>
      </div>
    </section>
  `,
})
export class Tokens {
  readonly s = inject(State);
  readonly project = input.required<string>();
  readonly list = listing('created_at', 'id', 'description');
  readonly tokens = this.s.query(
    () => ['tokens', this.project(), this.list.query()],
    () =>
      this.s.api.get('/api/v1/projects/{p}/tokens', {
        params: { path: { p: this.project() }, query: this.list.query() },
      }),
  );
  readonly model = signal({ description: '', expires: '90d', preview: '' });
  readonly fields = form(this.model, (p) => {
    required(p.expires, { message: 'Enter a duration such as 90d, or never.' });
    pattern(p.preview, /^([1-9]\d{0,9})?$/, { message: 'Enter a pull or merge request number.' });
  });
  readonly ids = { expires: fieldId('expires'), preview: fieldId('preview') };
  readonly scopes = signal(['preview:deploy']);
  readonly old = signal(0);
  allowed() {
    return this.scopes().filter((v) => !this.model().preview || v.startsWith('preview:'));
  }
  toggle(key: string) {
    this.scopes.update((a) => (a.includes(key) ? a.filter((x) => x !== key) : [...a, key]));
  }
  replace(t: Wire['ProjectToken']) {
    this.old.set(t.id);
    this.scopes.set(t.scopes);
    this.model.set({
      description: t.description ?? '',
      preview: t.preview?.toString() ?? '',
      expires: t.expires_at
        ? Math.max(1, Math.round((Date.parse(t.expires_at) - Date.parse(t.created_at)) / 86400000)) + 'd'
        : 'never',
    });
  }
  async revoke(t: Wire['ProjectToken']) {
    if (
      await this.s.confirm(
        'Revoke token #' + t.id + ' of ' + this.project() + '?',
        'Pipelines using this token will stop working.',
      )
    )
      this.s.write(this.s.api.delete('/api/v1/tokens/{id}', { params: { path: { id: t.id } } }));
  }
  create() {
    const v = this.model();
    this.s.write(
      this.s.api.post('/api/v1/projects/{p}/tokens', {
        params: { path: { p: this.project() } },
        body: { ...v, preview: Number(v.preview) || undefined, scopes: this.allowed() },
      }),
      (t) => {
        this.old.set(0);
        if (t.token) this.s.secrets.set([['Project token', t.token]]);
      },
      (e) =>
        applyServerErrors(e, {
          invalid_expiry: this.fields.expires,
          invalid_preview: this.fields.preview,
        }),
    );
  }
}
