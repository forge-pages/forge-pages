import { Component, inject, input, signal } from '@angular/core';
import { DatePipe } from '@angular/common';
import { FormField, form, pattern, required } from '@angular/forms/signals';
import { applyServerErrors, Fields, fieldId } from '../core/forms';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { Wire } from '@shared/api/client';
import { State } from '../core/state';
import { List, listing } from '../core/list';
import { Empty } from '../core/ui';
@Component({
  selector: 'fp-tokens',
  imports: [HlmButton, HlmInput, FormField, List, DatePipe, Fields, Empty],
  template: `
    <fp-list [list]="list" [page]="tokens.data()" [error]="tokens.error()">
      @if (tokens.data()?.items?.length) {
        <table class="table">
          <thead>
            <tr>
              <th scope="col">Token</th>
              <th scope="col">Scopes</th>
              <th scope="col">Created</th>
              <th scope="col">Expires</th>
              <th scope="col">Last used</th>
              <th scope="col" class="actions"><span class="sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody>
            @for (t of tokens.data()?.items; track t.id) {
              <tr>
                <td data-label="Token">
                  <strong>{{ t.description || 'Token' }}</strong><small>#{{ t.id }}</small>
                </td>
                <td data-label="Scopes">
                  <span class="badges">
                    @for (scope of t.scopes; track scope) {
                      <span class="badge">{{ scope }}</span>
                    }
                    @if (t.preview) {
                      <span class="badge">PR {{ t.preview }}</span>
                    }
                  </span>
                </td>
                <td data-label="Created" class="date">{{ t.created_at | date: 'medium' }}</td>
                <td data-label="Expires" class="date">
                  {{ t.expires_at ? (t.expires_at | date: 'medium') : 'Never' }}
                </td>
                <td data-label="Last used" class="date">
                  {{ t.last_used_at ? (t.last_used_at | date: 'medium') : 'Never' }}
                </td>
                <td class="actions">
                  <div class="line">
                    <button hlmBtn variant="outline" size="sm" (click)="replace(t)">Replace</button>
                    @if (t.capabilities?.delete) {
                      <button hlmBtn variant="destructive" size="sm" (click)="revoke(t)">Revoke</button>
                    }
                  </div>
                </td>
              </tr>
            }
          </tbody>
        </table>
      } @else {
        <fp-empty icon="lucideKeyRound" title="No project tokens"
          >Create a token for pipelines that deploy without OIDC, or to read protected sites from automation.</fp-empty
        >
      }
    </fp-list>
    <section class="form">
      <div class="card-head">
        <h2>{{ old() ? 'Replace token #' + old() : 'Create token' }}</h2>
      </div>
      <p class="muted">
        Preview deploy includes deletion. When replacing, migrate your pipeline before revoking the old token.
      </p>
      <div class="split">
        <label class="full">Description<input hlmInput autocomplete="off" [formField]="fields.description" /></label>
        <label
          >Expiry duration<input
            hlmInput
            placeholder="90d or never…"
            autocomplete="off"
            [formField]="fields.expires"
            [fpInvalid]="fields.expires"
            [fpInvalidId]="ids.expires" /><fp-error [field]="fields.expires" [id]="ids.expires"
        /></label>
        <label
          >Restrict to PR (optional)<input
            hlmInput
            inputmode="numeric"
            autocomplete="off"
            [formField]="fields.preview"
            [fpInvalid]="fields.preview"
            [fpInvalidId]="ids.preview" /><fp-error [field]="fields.preview" [id]="ids.preview"
        /></label>
      </div>
      <fieldset class="scopes">
        <legend>Scopes</legend>
        @for (group of ['production', 'preview']; track group) {
          <div class="line">
            <span class="scope-group">{{ group }}</span>
            @for (grant of ['read', 'deploy']; track grant) {
              <label class="line"
                ><input
                  type="checkbox"
                  [checked]="scopes().includes(group + ':' + grant)"
                  [disabled]="group === 'production' && !!model().preview"
                  (change)="toggle(group + ':' + grant)"
                />{{ grant }}</label
              >
            }
          </div>
        }
      </fieldset>
      <div class="form-actions">
        <button hlmBtn [disabled]="!allowed().length || fields().invalid()" (click)="create()">Create token</button>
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
