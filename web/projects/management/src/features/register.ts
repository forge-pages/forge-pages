import { Component, computed, ElementRef, inject, signal, viewChild } from '@angular/core';
import { RouterLink } from '@angular/router';
import { FormField, form, pattern, required } from '@angular/forms/signals';
import { applyServerErrors, branchName, Fields, fieldId } from '../core/forms';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmCheckbox } from '@spartan-ng/helm/checkbox';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideCheck, lucidePlus } from '@ng-icons/lucide';
import { Wire } from '@shared/api/client';
import { State } from '../core/state';
import { flag, listing, ListImports, text } from '../core/list';
import { Alert, Empty, PageHeader, Status } from '../core/ui';
import { Access, consequences, credentials, passwordFields } from './access';
import { ForgeFilter } from './filters';
import { NamespaceForm } from './namespace-form';

// Registers a project before its first upload: pick a discovered repository or enter its path, then its details.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    ListImports,
    ForgeFilter,
    NamespaceForm,
    HlmButton,
    HlmInput,
    HlmFieldImports,
    HlmCardImports,
    HlmTableImports,
    FormField,
    Access,
    Fields,
    Empty,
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
  readonly s = inject(State);
  readonly list = listing(['repo'], { forge: text, namespace: text, eligible: flag });
  readonly repos = this.s.query(
    () => ['repos', this.list.query()],
    () =>
      this.s.api.get('/api/v1/repositories', {
        params: { query: { ...this.list.query(), page_size: this.list.query().page_size ?? 10 } },
      }),
  );
  readonly model = signal({ repo: '', name: '', branch: 'main' });
  readonly fields = form(this.model, (p) => {
    required(p.repo, { message: 'Enter a repository.' });
    pattern(p.repo, /^\s*[^/\s]+(\/[^/\s]+){2,}\s*$/, { message: 'Use host/owner/repository.' });
    branchName(p.branch);
  });
  readonly ids = { repo: fieldId('repo'), name: fieldId('name'), branch: fieldId('branch') };
  readonly suggested = computed(() => this.model().repo.split('/').at(-1)?.toLowerCase() ?? '');
  readonly prod = viewChild.required<Access>('prod');
  readonly preview = viewChild.required<Access>('preview');
  // The namespace being enabled in the dialog, and the repository to pick once that worked.
  readonly enabling = signal<Wire['Repository'] | undefined>(undefined);
  readonly details = viewChild<ElementRef<HTMLElement>>('details');
  readonly reasons: Record<string, string> = {
    admin_required: 'Needs repository admin rights',
    already_registered: 'Already registered',
    namespace_disabled: 'Namespace not enabled',
  };
  path(row: Wire['Repository']) {
    return row.repo.startsWith(row.forge + '/') ? row.repo : row.forge + '/' + row.repo;
  }
  select(row: Wire['Repository']) {
    this.model.update((m) => ({ ...m, repo: this.path(row) }));
    const card = this.details()?.nativeElement;
    card?.scrollIntoView({ block: 'nearest' });
    card?.querySelector<HTMLElement>('input[id^=fp-name]')?.focus({ preventScroll: true });
  }
  async register() {
    const repo = this.model().repo.trim(),
      name = this.model().name.trim(),
      branch = this.model().branch.trim();
    const access = [this.prod(), this.preview()].flatMap((editor) => {
      const inherited = editor.inherited();
      return editor.value()
        ? consequences(editor)
        : [editor.label() + ': ' + editor.parent() + (inherited ? ' (' + inherited + ')' : '') + '.'];
    });
    if (
      !(await this.s.confirm(
        'Register ' + repo + '?',
        [
          'Its site will be ' + (name || this.suggested()) + '.' + this.s.info.data()?.base_domain + '.',
          ...access,
        ].join('\n'),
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
