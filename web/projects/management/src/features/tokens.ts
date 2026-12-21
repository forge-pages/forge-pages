import { Component, inject, input, signal } from '@angular/core';
import { DatePipe } from '@angular/common';
import { FormField, form, pattern, required } from '@angular/forms/signals';
import { applyServerErrors, Fields, fieldId } from '../core/forms';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { Wire } from '@shared/api/client';
import { State } from '../core/state';
import { List, listing } from '../core/list';
@Component({
  selector: 'fp-tokens',
  imports: [HlmButton, HlmInput, FormField, List, DatePipe, Fields],
  template: `
    <h2>Project tokens</h2>
    <fp-list [list]="list" [page]="tokens.data()" [error]="tokens.error()">
      @for (t of tokens.data()?.items; track t.id) {
        <div class="row">
          <strong
            >{{ t.description || 'Token' }} #{{ t.id
            }}<small
              >Created {{ t.created_at | date: 'medium' }} ·
              {{ t.expires_at ? 'Expires ' + (t.expires_at | date: 'medium') : 'Never expires' }}</small
            ><small>{{
              t.last_used_at ? 'Last used ' + (t.last_used_at | date: 'medium') : 'Never used'
            }}</small></strong
          >
          <div>
            {{ t.scopes.join(', ') }}
            @if (t.preview) {
              · PR {{ t.preview }}
            }
          </div>
          <div class="line">
            <button hlmBtn variant="outline" (click)="replace(t)">Replace</button>
            @if (t.capabilities?.delete) {
              <button hlmBtn variant="destructive" (click)="revoke(t)">Revoke</button>
            }
          </div>
        </div>
      } @empty {
        <p>No project tokens.</p>
      }
    </fp-list>
    <section>
      <h2>{{ old() ? 'Replace token #' + old() : 'Create token' }}</h2>
      <p>Preview deploy includes deletion. When replacing, migrate your pipeline before revoking the old token.</p>
      <label>Description<input hlmInput [formField]="fields.description" /></label>
      <label
        >Expiry duration<input
          hlmInput
          placeholder="90d or never"
          [formField]="fields.expires"
          [fpInvalid]="fields.expires"
          [fpInvalidId]="ids.expires" /><fp-error [field]="fields.expires" [id]="ids.expires"
      /></label>
      <label
        >Restrict to PR (optional)<input
          hlmInput
          inputmode="numeric"
          [formField]="fields.preview"
          [fpInvalid]="fields.preview"
          [fpInvalidId]="ids.preview" /><fp-error [field]="fields.preview" [id]="ids.preview"
      /></label>
      @for (group of ['production', 'preview']; track group) {
        <div class="line">
          <strong>{{ group }}</strong>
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
      <button hlmBtn [disabled]="!allowed().length || fields().invalid()" (click)="create()">Create token</button>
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
