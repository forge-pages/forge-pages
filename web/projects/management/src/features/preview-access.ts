import { Component, computed, inject, input, output, signal, viewChild } from '@angular/core';
import { FormField, form, pattern } from '@angular/forms/signals';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInput } from '@spartan-ng/helm/input';
import { applyServerErrors, Fields, fieldId } from '../core/forms';
import { State, message } from '../core/state';
import { Alert, FormDialog } from '../core/ui';
import { Access, consequences, passwordFields, sessionsNote } from './access';

// Changes who can read one preview, picked from the list or by its number before it is deployed.
@Component({
  selector: 'fp-preview-access',
  imports: [Access, Alert, Fields, FormDialog, FormField, HlmButton, HlmFieldImports, HlmInput],
  template: `
    <fp-dialog
      [title]="preview() ? 'Access of PR ' + preview() : 'Set access for a PR'"
      description="Protects one preview differently from the others. It ends when the preview is deleted or expires."
      [pending]="s.pending()"
      (closed)="closed.emit()"
      (submitted)="save()"
    >
      @if (!preview()) {
        <div hlmField>
          <label hlmFieldLabel [for]="id + '-input'">PR or MR number</label>
          <input
            hlmInput
            inputmode="numeric"
            autocomplete="off"
            [id]="id + '-input'"
            [formField]="fields.number"
            [fpInvalid]="fields.number"
            [fpInvalidId]="id"
          />
          <fp-error [field]="fields.number" [id]="id" />
          <p hlmFieldDescription>It doesn't need to be deployed yet.</p>
        </div>
      }
      @if (override.error() || project.error(); as error) {
        <fp-alert tone="error">{{ message(error) }}</fp-alert>
      }
      <fp-access
        label="Preview"
        parent="preview default"
        [parentMode]="project.data()?.previews?.effective"
        [current]="override.data()"
      />
      <button
        actions
        hlmBtn
        type="submit"
        [disabled]="
          !number() ||
          fields().invalid() ||
          !!access().error() ||
          !access().value() ||
          !override.isSuccess() ||
          !project.isSuccess()
        "
      >
        Update access
      </button>
    </fp-dialog>
  `,
})
export class PreviewAccess {
  readonly s = inject(State);
  readonly name = input.required<string>();
  readonly preview = input<number>();
  readonly closed = output();
  readonly access = viewChild.required(Access);
  readonly model = signal({ number: '' });
  readonly fields = form(this.model, (p) =>
    pattern(p.number, /^[1-9]\d{0,9}$/, { message: 'Enter a pull or merge request number.' }),
  );
  readonly message = message;
  readonly id = fieldId('pr');
  readonly number = computed(() => this.preview() ?? (Number(this.model().number) || 0));
  readonly path = computed(() => ({ p: this.name(), n: this.number() }));
  readonly override = this.s.query(
    () => ['override', this.name(), this.number()],
    () => this.s.api.get('/api/v1/projects/{p}/previews/{n}/access', { params: { path: this.path() } }),
    () => this.number() > 0 && this.fields().valid(),
  );
  readonly project = this.s.query(
    () => ['access', this.name()],
    () => this.s.api.get('/api/v1/projects/{p}/access', { params: { path: { p: this.name() } } }),
  );
  async save() {
    const access = this.access(),
      body = access.value(),
      n = this.number();
    const lines = [...consequences(access, { repoPrivate: this.project.data()?.repo_private }), sessionsNote];
    if (!body || !(await this.s.confirm('Change access of PR ' + n + '?', lines.join('\n')))) return;
    const fields = { ...passwordFields(access), invalid_preview: this.fields.number };
    access.clearSecrets();
    await this.s.write(
      this.s.api.put('/api/v1/projects/{p}/previews/{n}/access', { params: { path: this.path() }, body }),
      (v) => {
        if (v.generated_password) this.s.secrets.set([['PR ' + n + ' password', v.generated_password]]);
        this.closed.emit();
      },
      (e) => applyServerErrors(e, fields),
    );
  }
}
