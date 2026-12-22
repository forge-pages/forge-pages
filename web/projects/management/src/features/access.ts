import { Owner } from './owner';
import { Component, computed, inject, input, signal, viewChild } from '@angular/core';
import { DatePipe } from '@angular/common';
import { RouterLink } from '@angular/router';
import { FormField, form, pattern, required, validate } from '@angular/forms/signals';
import { applyServerErrors, Fields, fieldId } from '../core/forms';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { Wire } from '@shared/api/client';
import { State } from '../core/state';
import { List, listing } from '../core/list';
import { Empty } from '../core/ui';

export function passwordLengthError(password: string) {
  return Array.from(password).length < 8 || new TextEncoder().encode(password).length > 256
    ? 'Use at least 8 characters and at most 256 bytes.'
    : '';
}
export function passwordError(password: string, repeat: string) {
  return passwordLengthError(password) || (password === repeat ? '' : 'Passwords must match.');
}
// Server codes for a rejected password, attached to the password field of the editor that sent one.
export const passwordCodes = ['password_too_short', 'password_too_long', 'invalid_password', 'password_required'];
export function passwordFields(...editors: (Access | undefined)[]) {
  const manual = editors.filter((e) => e?.model().mode === 'password' && !e.model().generate) as Access[];
  return Object.fromEntries(passwordCodes.map((code) => [code, manual.map((e) => e.fields.password)]));
}
export const warning =
  'Public access exposes content even from private repositories. Inheritance may broaden access or remove a password. Changes end affected viewer sessions. Token reads continue.';
export function credentials(s: State, v: Wire['ProjectWriteResult']) {
  const values: [string, string][] = [];
  if (v.production_password) values.push(['Production password', v.production_password]);
  if (v.preview_password) values.push(['Preview password', v.preview_password]);
  s.secrets.set(values);
}

@Component({
  selector: 'fp-access',
  imports: [FormField, HlmInput, Fields, DatePipe],
  template: `
    <h3>{{ label() }}</h3>
    @if (current(); as c) {
      <p class="muted">Configured {{ c.configured }} · Effective {{ c.effective }} via {{ c.source }}</p>
      @if (c.pending) {
        <p class="muted">Pending until {{ c.pending_expires_at | date: 'medium' }}</p>
      }
      @for (note of c.warnings; track note) {
        <p class="warning">{{ note }}</p>
      }
    }
    <label
      >{{ label() }} policy<select [formField]="fields.mode">
        <option value="">Keep default or current policy</option>
        <option value="inherit">Inherit from parent</option>
        <option value="private">Private · repository readers</option>
        <option value="public">Public · anyone</option>
        <option value="password">Password · set or rotate</option>
      </select></label
    >
    @if (model().mode === 'password') {
      <label class="line"
        ><input
          type="checkbox"
          [checked]="model().generate"
          (change)="fields.generate().value.set($event.target.checked)"
        />Generate password</label
      >
      @if (!model().generate) {
        <label
          >New password<input
            hlmInput
            type="password"
            autocomplete="new-password"
            [formField]="fields.password"
            [fpInvalid]="fields.password"
            [fpInvalidId]="ids.password" /><fp-error [field]="fields.password" [id]="ids.password"
        /></label>
        <label
          >Repeat password<input
            hlmInput
            type="password"
            autocomplete="new-password"
            [formField]="fields.repeat"
            [fpInvalid]="fields.repeat"
            [fpInvalidId]="ids.repeat" /><fp-error [field]="fields.repeat" [id]="ids.repeat"
        /></label>
      }
    }
  `,
})
export class Access {
  readonly label = input.required<string>();
  readonly current = input<Wire['EnvironmentAccess']>();
  readonly model = signal({ mode: '', generate: true, password: '', repeat: '' });
  readonly fields = form(this.model, (p) => {
    validate(p.password, ({ value, valueOf }) => {
      const message = valueOf(p.mode) === 'password' && !valueOf(p.generate) ? passwordLengthError(value()) : '';
      return message ? { kind: 'length', message } : undefined;
    });
    validate(p.repeat, ({ value, valueOf }) =>
      valueOf(p.mode) === 'password' && !valueOf(p.generate) && value() !== valueOf(p.password)
        ? { kind: 'mismatch', message: 'Passwords must match.' }
        : undefined,
    );
  });
  readonly ids = { password: fieldId('password'), repeat: fieldId('repeat') };
  // Blocks submission while a manual password is invalid, including a server rejection.
  readonly error = computed(() => {
    const v = this.model();
    if (v.mode !== 'password' || v.generate) return '';
    return [...this.fields.password().errors(), ...this.fields.repeat().errors()][0]?.message ?? '';
  });
  value(): Wire['AccessUpdate'] | undefined {
    const { mode, generate, password } = this.model();
    if (!mode) return undefined;
    if (mode !== 'password') return { mode };
    return generate ? { mode, generate_password: true } : { mode, password };
  }
  clear() {
    this.model.set({ mode: '', generate: true, password: '', repeat: '' });
  }
  // Typed passwords leave memory as soon as a request is sent; the chosen policy stays for a retry.
  clearSecrets() {
    this.model.update((m) => ({ ...m, password: '', repeat: '' }));
  }
}

@Component({
  imports: [Owner, List, HlmButton, HlmInput, FormField, Access, Fields, Empty, RouterLink],
  templateUrl: 'register.html',
})
export class Register {
  readonly s = inject(State);
  readonly list = listing('repo', 'forge');
  readonly filters = computed(() => {
    const p = this.list.params();
    return {
      ...this.list.query(),
      forge: p['forge'],
      namespace: p['namespace'],
      eligible: p['eligible'] === 'true' ? true : undefined,
    };
  });
  readonly repos = this.s.query(
    () => ['repos', this.filters()],
    () => this.s.api.get('/api/v1/repositories', { params: { query: this.filters() } }),
  );
  readonly model = signal({ repo: '', name: '', branch: 'main' });
  readonly fields = form(this.model, (p) => {
    required(p.repo, { message: 'Enter a repository.' });
    pattern(p.repo, /^\s*[^/\s]+(\/[^/\s]+){2,}\s*$/, { message: 'Use host/owner/repository.' });
    required(p.branch, { message: 'Enter a production branch.' });
  });
  readonly ids = { repo: fieldId('repo'), name: fieldId('name'), branch: fieldId('branch') };
  readonly suggested = computed(() => this.model().repo.split('/').at(-1)?.toLowerCase() ?? '');
  readonly prod = viewChild.required<Access>('prod');
  readonly preview = viewChild.required<Access>('preview');
  readonly warning = warning;
  readonly reasons: Record<string, string> = {
    admin_required: 'Needs repository admin rights',
    already_registered: 'Already registered',
    namespace_disabled: 'Namespace not enabled',
  };
  select(row: Wire['Repository']) {
    this.model.update((m) => ({
      ...m,
      repo: row.repo.startsWith(row.forge + '/') ? row.repo : row.forge + '/' + row.repo,
    }));
  }
  async enable(row: Wire['Repository'], identity: string) {
    if (
      await this.s.confirm(
        'Enable ' + row.namespace + '?',
        'Repository writers in this namespace will be able to deploy. Membership vouches for ownership and grants no project rights.',
      )
    ) {
      this.s.write(
        this.s.api.post('/api/v1/namespaces', { body: { namespace: row.namespace, identity: identity || undefined } }),
        () => this.select(row),
      );
    }
  }
  async register() {
    const { name, branch } = this.model();
    const repo = this.model().repo.trim();
    if (
      !(await this.s.confirm(
        'Register ' + repo + '?',
        warning + ' These policies apply to production and future previews.',
      ))
    )
      return;
    const body = {
      repo,
      name: name || undefined,
      production_branch: branch,
      production_access: this.prod().value(),
      preview_access: this.preview().value(),
    };
    const fields = {
      ...passwordFields(this.prod(), this.preview()),
      invalid_repo: this.fields.repo,
      project_exists: this.fields.repo,
      invalid_name: this.fields.name,
      name_taken: this.fields.name,
      invalid_branch: this.fields.branch,
    };
    this.prod().clearSecrets();
    this.preview().clearSecrets();
    await this.s.write(
      this.s.api.post('/api/v1/projects', { body }),
      (v) => {
        this.prod().clear();
        this.preview().clear();
        credentials(this.s, v);
        void this.s.router.navigate(['/projects', v.name]);
      },
      (e) => applyServerErrors(e, fields),
    );
  }
}
