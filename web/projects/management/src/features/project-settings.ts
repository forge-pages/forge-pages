import { Component, computed, inject, input, linkedSignal, viewChild } from '@angular/core';
import { Router } from '@angular/router';
import { form } from '@angular/forms/signals';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideTrash2 } from '@ng-icons/lucide';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { Wire } from '@shared/api/client';
import { Confirm } from '../core/confirm';
import { message } from '../core/errors';
import { applyServerErrors, branchName } from '../core/forms';
import { Secrets } from '../core/secrets';
import { Server } from '../core/server';
import { TextField } from '../core/text-field';
import { Alert, Facts } from '../core/ui';
import { Access, consequences, credentials, passwordFields, sessionsNote } from './access';
import { AccessMode } from './project-shared';

// The production branch and who can read the site, then deleting the project; read-only without the rights.
@Component({
  selector: 'fp-project-settings',
  host: { class: 'grid min-w-0 gap-5' },
  imports: [Access, AccessMode, Alert, Facts, HlmButton, HlmCardImports, HlmFieldImports, NgIcon, TextField],
  providers: [provideIcons({ lucideTrash2 })],
  template: `
    @if (project().capabilities?.update) {
      <form hlmCard novalidate (submit)="$event.preventDefault(); save()">
        <div hlmCardHeader>
          <h2 hlmCardTitle>Project settings</h2>
        </div>
        <div hlmCardContent>
          @if (access.error()) {
            <fp-alert tone="error" class="mb-5">{{ message(access.error()) }}</fp-alert>
          }
          <div hlmFieldGroup class="grid gap-5 sm:grid-cols-2">
            <fp-text-field label="Production branch" [field]="fields.branch" />
            <div class="hidden sm:block"></div>
            <fp-access
              #prod
              label="Production"
              [current]="project().production_access"
              [parentMode]="server.info.data()?.default_access?.production"
            />
            <fp-access
              #preview
              label="Preview"
              [current]="project().preview_access"
              [parentMode]="server.info.data()?.default_access?.previews"
            />
          </div>
        </div>
        <div hlmCardFooter class="justify-end">
          <button
            hlmBtn
            type="submit"
            [disabled]="
              !access.isSuccess() ||
              fields().invalid() ||
              !!prod.error() ||
              !!preview.error() ||
              (model().branch.trim() === project().production_branch && !prod.value() && !preview.value())
            "
          >
            Save settings
          </button>
        </div>
      </form>
    } @else {
      <section hlmCard>
        <div hlmCardHeader>
          <h2 hlmCardTitle>Project settings</h2>
          <p hlmCardDescription>Ask someone who administers the repository to change them.</p>
        </div>
        <div hlmCardContent>
          <dl fpFacts>
            <dt>Production branch</dt>
            <dd>
              <code translate="no">{{ project().production_branch }}</code>
            </dd>
            <dt>Production access</dt>
            <dd class="flex flex-wrap items-center gap-2">
              <fp-access-mode [access]="project().production_access" />
            </dd>
            <dt>Preview access</dt>
            <dd class="flex flex-wrap items-center gap-2">
              <fp-access-mode [access]="project().preview_access" />
            </dd>
          </dl>
        </div>
      </section>
    }
    @if (project().capabilities?.delete) {
      <section hlmCard class="ring-destructive/40">
        <div hlmCardHeader>
          <h2 hlmCardTitle class="text-destructive">Danger zone</h2>
          <p hlmCardDescription>Delete the project with all deployments, previews, credentials and domain bindings.</p>
          <div hlmCardAction>
            <button hlmBtn variant="destructive" (click)="remove()">
              <ng-icon name="lucideTrash2" aria-hidden="true" />Delete project
            </button>
          </div>
        </div>
      </section>
    }
  `,
})
export class ProjectSettings {
  readonly server = inject(Server);
  private readonly confirm = inject(Confirm);
  private readonly router = inject(Router);
  private readonly secrets = inject(Secrets);
  readonly project = input.required<Wire['Project']>();
  private readonly path = computed(() => ({ p: this.project().name }));
  // Who can read the site and what a change would affect; only people who can change it need that.
  readonly access = this.server.query(
    () => ['project', this.project().name, 'access'],
    () => this.server.api.get('/api/v1/projects/{p}/access', { params: { path: this.path() } }),
    () => !!this.project().capabilities?.update,
  );
  readonly prod = viewChild<Access>('prod');
  readonly preview = viewChild<Access>('preview');
  // Edits last until the saved branch changes, not until the next refetch.
  private readonly savedBranch = computed(() => this.project().production_branch ?? '');
  readonly model = linkedSignal(() => ({ branch: this.savedBranch() }));
  readonly fields = form(this.model, (p) => branchName(p.branch));
  readonly message = message;
  async save() {
    const prod = this.prod()!,
      preview = this.preview()!,
      branch = this.model().branch.trim(),
      name = this.project().name;
    const repoPrivate = this.access.data()?.repo_private;
    const lines = [
      ...consequences(prod, { repoPrivate }),
      ...consequences(preview, {
        repoPrivate,
        overrides: this.access.data()?.override_count,
        existing: 'Applies to existing previews at once.',
      }),
    ];
    if (
      lines.length &&
      !(await this.confirm.ask('Change access of ' + name + '?', [...lines, sessionsNote].join('\n')))
    )
      return;
    const body = { production_branch: branch, production_access: prod.value(), preview_access: preview.value() };
    const fields = { ...passwordFields(prod, preview), invalid_branch: this.fields.branch };
    prod.clearSecrets();
    preview.clearSecrets();
    void this.server.write(this.server.api.patch('/api/v1/projects/{p}', { params: { path: this.path() }, body }), {
      changes: [['project', name], ['projects']],
      done: (v) => {
        prod.clear();
        preview.clear();
        this.secrets.show(credentials(v));
      },
      toFields: (e) => applyServerErrors(e, fields),
    });
  }
  async remove() {
    const { name } = this.project();
    if (
      await this.confirm.ask(
        'Delete project?',
        'All deployments, previews, credentials and domain bindings will be removed.',
        { name },
      )
    )
      void this.server.write(this.server.api.delete('/api/v1/projects/{p}', { params: { path: this.path() } }), {
        changes: [
          ['project', name],
          ['projects'],
          ['namespace'],
          ['repositories'],
          ['certificates'],
          ['accounts', 'impact'],
        ],
        done: () => {
          void this.router.navigate(['/projects']);
          return 'Deleted ' + name + '.';
        },
      });
  }
}
