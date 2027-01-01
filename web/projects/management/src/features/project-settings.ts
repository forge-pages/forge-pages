import { Component, computed, inject, input, linkedSignal, viewChild } from '@angular/core';
import { Router } from '@angular/router';
import { form } from '@angular/forms/signals';
import { NgIcon } from '@ng-icons/core';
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
  template: `
    @if (project().capabilities.update) {
      <form hlmCard novalidate (submit)="$event.preventDefault(); save()">
        <div hlmCardHeader>
          <h2 hlmCardTitle>Project settings</h2>
        </div>
        <div hlmCardContent>
          @if (access.error()) {
            <fp-alert tone="error" class="mb-5">{{ message(access.error()) }}</fp-alert>
          }
          <div hlmFieldGroup class="grid gap-5 sm:grid-cols-2">
            <fieldset hlmFieldSet class="sm:col-span-2 sm:max-w-md">
              <legend hlmFieldLegend>Deployment</legend>
              <fp-text-field label="Production branch" [field]="fields.branch" />
            </fieldset>
            <fieldset hlmFieldSet class="sm:col-span-2 grid gap-5 sm:grid-cols-2">
              <legend hlmFieldLegend>Site access</legend>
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
            </fieldset>
          </div>
        </div>
        <div hlmCardFooter class="flex-wrap justify-end gap-3">
          @if (model().branch.trim() !== project().production_branch || prod.value() || preview.value()) {
            <div class="me-auto min-w-0 wrap-anywhere text-sm" role="status">
              <strong>Unsaved changes</strong>
              @if (model().branch.trim() !== project().production_branch) {
                <p>Branch {{ project().production_branch }} → {{ model().branch.trim() }}</p>
              }
              @if (prod.value()) {
                <p>Production {{ project().production_access?.effective }} → {{ prod.summary() }}</p>
              }
              @if (preview.value()) {
                <p>Preview {{ project().preview_access?.effective }} → {{ preview.summary() }}</p>
              }
            </div>
            <button
              hlmBtn
              type="button"
              variant="outline"
              (click)="fields().reset({ branch: savedBranch() }); prod.clear(); preview.clear()"
            >
              Discard changes
            </button>
          }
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
    @if (project().capabilities.delete) {
      <section hlmCard class="mt-4 ring-destructive/40">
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
    () => !!this.project().capabilities.update,
  );
  readonly prod = viewChild<Access>('prod');
  readonly preview = viewChild<Access>('preview');
  // Edits last until the saved branch changes, not until the next refetch.
  readonly savedBranch = computed(() => this.project().production_branch ?? '');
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
      !(await this.confirm.ask('Change access', 'Change access of ' + name + '?', [...lines, sessionsNote].join('\n')))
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
        'Delete project',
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
