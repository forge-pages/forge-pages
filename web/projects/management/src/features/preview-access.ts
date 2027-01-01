import { Component, computed, inject, input, output, signal, viewChild } from '@angular/core';
import { form, pattern } from '@angular/forms/signals';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { Confirm } from '../core/confirm';
import { message } from '../core/errors';
import { applyServerErrors } from '../core/forms';
import { Secrets } from '../core/secrets';
import { Server } from '../core/server';
import { TextField } from '../core/text-field';
import { Alert, FormDialog } from '../core/ui';
import { Access, consequences, passwordFields, sessionsNote } from './access';

// Changes who can read one preview, picked from the list or by its number before it is deployed.
@Component({
  selector: 'fp-preview-access',
  imports: [Access, Alert, FormDialog, HlmButton, HlmFieldImports, TextField],
  template: `
    <fp-dialog
      [title]="preview() ? 'Access of PR ' + preview() : 'Set access for a PR'"
      description="Protects one preview differently from the others. It ends when the preview is deleted or expires."
      [pending]="server.pending()"
      (closed)="closed.emit()"
      (submitted)="save()"
    >
      @if (!preview()) {
        <fp-text-field label="PR or MR number" inputmode="numeric" [field]="fields.number">
          <p hlmFieldDescription>It doesn't need to be deployed yet.</p>
        </fp-text-field>
      }
      @if (override.error() || project.error(); as error) {
        <fp-alert tone="error">{{ message(error) }}</fp-alert>
      }
      @if (number() && override.isFetching()) {
        <p role="status">Checking access…</p>
      } @else if (number() && override.isSuccess()) {
        <p>
          {{
            override.data()?.configured && override.data()?.configured !== 'inherit'
              ? 'Editing an existing override'
              : 'Using the preview default. Saving a different mode creates an override.'
          }}
        </p>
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
  private readonly confirm = inject(Confirm);
  private readonly secrets = inject(Secrets);
  readonly server = inject(Server);
  readonly name = input.required<string>();
  readonly preview = input<number>();
  readonly closed = output();
  readonly access = viewChild.required(Access);
  readonly model = signal({ number: '' });
  readonly fields = form(this.model, (p) =>
    pattern(p.number, /^[1-9]\d{0,9}$/, { message: 'Enter a pull or merge request number.' }),
  );
  readonly message = message;
  readonly number = computed(() => this.preview() ?? (Number(this.model().number) || 0));
  readonly path = computed(() => ({ p: this.name(), n: this.number() }));
  readonly override = this.server.query(
    () => ['project', this.name(), 'previews', this.number(), 'access'],
    () => this.server.api.get('/api/v1/projects/{p}/previews/{n}/access', { params: { path: this.path() } }),
    () => this.number() > 0 && this.fields().valid(),
  );
  readonly project = this.server.query(
    () => ['project', this.name(), 'access'],
    () => this.server.api.get('/api/v1/projects/{p}/access', { params: { path: { p: this.name() } } }),
  );
  async save() {
    const access = this.access(),
      body = access.value(),
      n = this.number();
    const lines = [...consequences(access, { repoPrivate: this.project.data()?.repo_private }), sessionsNote];
    if (!body || !(await this.confirm.ask('Change access', 'Change access of PR ' + n + '?', lines.join('\n')))) return;
    const fields = { ...passwordFields(access), invalid_preview: this.fields.number };
    access.clearSecrets();
    await this.server.write(
      this.server.api.put('/api/v1/projects/{p}/previews/{n}/access', { params: { path: this.path() }, body }),
      {
        changes: [['project', this.name()]],
        done: ({ generated_password }) => {
          if (generated_password) this.secrets.show([{ label: 'PR ' + n + ' password', value: generated_password }]);
          this.closed.emit();
        },
        toFields: (e) => applyServerErrors(e, fields),
      },
    );
  }
}
