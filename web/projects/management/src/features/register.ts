import { Component, computed, ElementRef, inject, signal, viewChild } from '@angular/core';
import { Router, RouterLink } from '@angular/router';
import { form, pattern, required } from '@angular/forms/signals';
import { applyServerErrors, branchName } from '../core/forms';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmCheckbox } from '@spartan-ng/helm/checkbox';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideCheck, lucidePlus } from '@ng-icons/lucide';
import { Wire } from '@shared/api/client';
import { Confirm } from '../core/confirm';
import { Secrets } from '../core/secrets';
import { Server } from '../core/server';
import { TextField } from '../core/text-field';
import { flag, listing, ListImports, text } from '../core/list';
import { Alert, Empty, ForgeLink, PageHeader, Status } from '../core/ui';
import { Access, consequences, credentials, passwordFields, publicNote } from './access';
import { ForgeFilter, NamespaceFilter } from './filters';
import { NamespaceForm } from './namespace-form';
import { defaultNames } from './project-shared';

// Registers a project before its first upload: pick a discovered repository or enter its path, then its details.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    ListImports,
    ForgeFilter,
    NamespaceFilter,
    NamespaceForm,
    HlmButton,
    HlmFieldImports,
    HlmCardImports,
    HlmTableImports,
    Access,
    TextField,
    Empty,
    ForgeLink,
    RouterLink,
    HlmCheckbox,
    PageHeader,
    Status,
    Alert,
    NgIcon,
  ],
  providers: [provideIcons({ lucidePlus, lucideCheck })],
  templateUrl: 'register.html',
})
export class Register {
  private readonly confirm = inject(Confirm);
  private readonly router = inject(Router);
  private readonly secrets = inject(Secrets);
  readonly server = inject(Server);
  readonly list = listing(['repo'], { forge: text, namespace: text, eligible: flag });
  readonly repos = this.server.query(
    () => ['repositories', this.list.query()],
    () =>
      this.server.api.get('/api/v1/repositories', {
        params: { query: { ...this.list.query(), page_size: this.list.query().page_size ?? 10 } },
      }),
  );
  readonly model = signal({ repo: '', name: '', branch: 'main' });
  readonly fields = form(this.model, (p) => {
    required(p.repo, { message: 'Enter a repository.' });
    pattern(p.repo, /^\s*[^/\s]+(\/[^/\s]+){2,}\s*$/, { message: 'Use host/owner/repository.' });
    branchName(p.branch);
  });
  readonly suggested = computed(() => defaultNames(this.model().repo));
  readonly prod = viewChild.required<Access>('prod');
  readonly preview = viewChild.required<Access>('preview');
  // The namespace being enabled in the dialog, and the repository to pick once that worked.
  readonly enabling = signal<Wire['Repository'] | undefined>(undefined);
  readonly details = viewChild.required<ElementRef<HTMLElement>>('details');
  readonly name = viewChild.required<TextField>('name');
  readonly reasons: Record<Wire['RegistrationBlock'], string> = {
    admin_required: 'Needs repository admin rights',
    already_registered: 'Already registered',
    namespace_disabled: 'Namespace not enabled',
  };
  path(row: Wire['Repository']) {
    return row.repo.startsWith(row.forge + '/') ? row.repo : row.forge + '/' + row.repo;
  }
  select(row: Wire['Repository']) {
    this.model.update((m) => ({ ...m, repo: this.path(row) }));
    this.details().nativeElement.scrollIntoView({ block: 'nearest' });
    this.name().focus({ preventScroll: true });
  }
  async register() {
    const repo = this.model().repo.trim(),
      name = this.model().name.trim(),
      branch = this.model().branch.trim();
    const domain = '.' + this.server.info.data()?.base_domain;
    const [first, second] = name ? [name] : this.suggested();
    const site = first
      ? 'Its site will be ' + first + domain + (second ? ', or ' + second + domain + ' if that is taken.' : '.')
      : 'The server shortens the name of its site.';
    const access = [this.prod(), this.preview()].flatMap((editor) => {
      const inherited = editor.inherited();
      return editor.value()
        ? consequences(editor)
        : [
            editor.label() + ': ' + editor.parent() + (inherited ? ' (' + inherited + ')' : '') + '.',
            ...(inherited === 'public' ? [publicNote] : []),
          ];
    });
    if (!(await this.confirm.ask('Register ' + repo + '?', [site, ...access].join('\n')))) return;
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
    await this.server.write(this.server.api.post('/api/v1/projects', { body }), {
      changes: [['projects'], ['repositories'], ['namespace']],
      done: (v) => {
        this.prod().clear();
        this.preview().clear();
        this.secrets.show(credentials(v));
        void this.router.navigate(['/projects', v.name]);
      },
      toFields: (e) => applyServerErrors(e, fields),
    });
  }
}
