import { Component, computed, effect, inject, linkedSignal, signal, untracked, viewChild } from '@angular/core';
import { DatePipe } from '@angular/common';
import { ActivatedRoute, RouterLink, Routes } from '@angular/router';
import { toSignal } from '@angular/core/rxjs-interop';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { Wire } from '@shared/api/client';
import { State, message } from '../core/state';
import { List, listing } from '../core/list';
import { Access, credentials, passwordFields, Register, warning } from './access';
import { applyServerErrors, Fields, fieldId } from '../core/forms';
import { FormField, form, pattern, required } from '@angular/forms/signals';
import { Tokens } from './tokens';
import {
  Alert,
  Empty,
  Facts,
  Loading,
  PageHeader,
  Select,
  Status,
  short,
  size,
  tabList,
  tabTrigger,
  type Option,
} from '../core/ui';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputGroupImports } from '@spartan-ng/helm/input-group';
import { HlmTooltipImports } from '@spartan-ng/helm/tooltip';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideArrowRight,
  lucideCheck,
  lucideCopy,
  lucideExternalLink,
  lucidePencil,
  lucidePlus,
  lucideRefreshCw,
  lucideSettings,
  lucideTrash2,
  lucideTriangleAlert,
  lucideUndo2,
} from '@ng-icons/lucide';

// SimUI page header + data table: register action, toolbar filters, project table, pagination.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    RouterLink,
    HlmButton,
    HlmInput,
    HlmTableImports,
    DatePipe,
    List,
    Empty,
    PageHeader,
    Select,
    Status,
    NgIcon,
  ],
  providers: [provideIcons({ lucidePlus, lucideExternalLink, lucideTriangleAlert })],
  template: `
    <fp-page-header title="Projects">
      <p description>Sites published from your repositories, with their production access and previews.</p>
      <a actions hlmBtn routerLink="/projects/register/new"
        ><ng-icon name="lucidePlus" aria-hidden="true" />Register project</a
      >
    </fp-page-header>
    <fp-list [list]="list" [page]="projects.data()" [error]="projects.error()">
      <input
        filters
        hlmInput
        class="flex-[1_1_8rem]"
        placeholder="Forge"
        aria-label="Forge"
        [value]="filters().forge ?? ''"
        (change)="list.change('forge', $any($event.target).value)"
      />
      <input
        filters
        hlmInput
        class="flex-[1_1_8rem]"
        placeholder="Namespace"
        aria-label="Namespace"
        [value]="filters().namespace ?? ''"
        (change)="list.change('namespace', $any($event.target).value)"
      />
      <fp-select
        filters
        hideLabel
        class="flex-[1_1_8rem]"
        label="Access"
        [options]="accessOptions"
        [value]="filters().access ?? ''"
        (valueChange)="list.change('access', $event)"
      />
      @if (projects.data()?.items?.length) {
        <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
          <table hlmTable>
            <thead hlmTHead>
              <tr hlmTr>
                <th hlmTh scope="col" class="ps-3">Project</th>
                <th hlmTh scope="col">Production</th>
                <th hlmTh scope="col">Access</th>
                <th hlmTh scope="col" class="text-end">Previews</th>
                <th hlmTh scope="col">Updated</th>
                <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody hlmTBody>
              @for (p of projects.data()?.items; track p.name) {
                <tr hlmTr>
                  <td hlmTd class="ps-3 whitespace-normal">
                    <div class="grid gap-0.5">
                      <a class="font-medium" [routerLink]="['/projects', p.name]">{{ p.name }}</a>
                      <span class="text-muted-foreground" translate="no">{{ p.forge }}/{{ p.repo }}</span>
                      @if (!p.namespace_enabled) {
                        <a
                          class="text-warning inline-flex items-center gap-1"
                          [routerLink]="'/namespaces/' + p.namespace"
                          ><ng-icon name="lucideTriangleAlert" size="14" aria-hidden="true" />Namespace disabled</a
                        >
                      }
                      @for (note of p.production_access?.warnings; track note) {
                        <span class="text-destructive inline-flex items-start gap-1"
                          ><ng-icon name="lucideTriangleAlert" size="14" class="mt-px shrink-0" aria-hidden="true" />{{
                            note
                          }}</span
                        >
                      }
                    </div>
                  </td>
                  <td hlmTd>
                    @if (p.active_deployment) {
                      #{{ p.active_deployment }}
                    } @else {
                      <span class="text-muted-foreground">No deployment</span>
                    }
                  </td>
                  <td hlmTd><fp-status [value]="p.production_access?.effective" /></td>
                  <td hlmTd class="text-end tabular-nums">{{ p.previews }}</td>
                  <td hlmTd class="tabular-nums">{{ p.updated_at | date: 'medium' }}</td>
                  <td hlmTd class="pe-3 text-end">
                    @if (p.active_deployment) {
                      <a hlmBtn variant="outline" size="sm" [href]="p.url" target="_blank" rel="noopener noreferrer"
                        >Open site<ng-icon name="lucideExternalLink" aria-hidden="true"
                      /></a>
                    }
                  </td>
                </tr>
              }
            </tbody>
          </table>
        </div>
      } @else {
        <fp-empty icon="lucideFolderGit2" title="No projects yet"
          >Register a repository you administer to publish its site and pull request previews.
          <a actions hlmBtn routerLink="/projects/register/new"
            ><ng-icon name="lucidePlus" aria-hidden="true" />Register project</a
          >
          <ng-container links>
            <a routerLink="/account/identities">Link an identity</a>
            <a routerLink="/namespaces">Enable a namespace</a>
            @if (s.admin()) {
              <a routerLink="/admin/invites">Invite teammates</a>
              <a href="https://github.com/forge-pages/forge-pages/blob/main/docs/guides/operator.md">Operator guide</a>
            }
          </ng-container>
        </fp-empty>
      }
    </fp-list>
  `,
})
class Projects {
  readonly s = inject(State);
  readonly list = listing('name', 'created_at', 'updated_at', 'repo', 'forge');
  readonly filters = computed(() => {
    const p = this.list.params();
    return { ...this.list.query(), forge: p['forge'], namespace: p['namespace'], access: p['access'] };
  });
  readonly accessOptions: Option[] = [
    { value: '', label: 'All access' },
    { value: 'public', label: 'Public' },
    { value: 'private', label: 'Private' },
    { value: 'password', label: 'Password' },
  ];
  readonly projects = this.s.query(
    () => ['projects', this.filters()],
    () => this.s.api.get('/api/v1/projects', { params: { query: this.filters() } }),
  );
}

@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    RouterLink,
    HlmButton,
    HlmInput,
    HlmTableImports,
    HlmCardImports,
    HlmFieldImports,
    HlmInputGroupImports,
    HlmTooltipImports,
    DatePipe,
    List,
    Access,
    Tokens,
    FormField,
    Fields,
    Empty,
    PageHeader,
    Facts,
    Status,
    Alert,
    Loading,
    NgIcon,
  ],
  providers: [
    provideIcons({
      lucideArrowRight,
      lucideCheck,
      lucideCopy,
      lucideExternalLink,
      lucidePencil,
      lucideRefreshCw,
      lucideSettings,
      lucideTrash2,
      lucideUndo2,
    }),
  ],
  templateUrl: 'project.html',
})
class Project {
  readonly s = inject(State);
  readonly route = inject(ActivatedRoute);
  readonly params = toSignal(this.route.params, { initialValue: this.route.snapshot.params });
  readonly name = computed<string>(() => this.params()['project']);
  readonly section = this.route.snapshot.data['section'] as string;
  readonly id = computed(() => Number(this.params()['id']));
  readonly path = computed(() => ({ p: this.name() }));
  readonly project = this.s.query(
    () => ['project', this.name()],
    () => this.s.api.get('/api/v1/projects/{p}', { params: { path: this.path() } }),
    () => true,
    (p) =>
      !p.active_deployment ||
      (this.section !== 'domains' && p.domains?.some((d) => !d.verified || d.tls?.state === 'pending') === true),
  );
  readonly dns = this.s.query(
    () => ['domain', this.name()],
    () => this.s.api.get('/api/v1/projects/{p}/domain', { params: { path: this.path() } }),
    () => this.section === 'domains',
    (v) => v.domains?.some((d) => !d.verified || d.tls?.state === 'pending'),
  );
  readonly tabs = computed(() => [
    'overview',
    'deployments',
    'previews',
    'domains',
    ...(this.project.data()?.capabilities?.manage_tokens ? ['tokens'] : []),
    'settings',
  ]);
  readonly dl = listing('created_at', 'id', 'status', 'environment');
  readonly pl = listing('number', 'updated_at', 'expires_at');
  readonly deployments = this.s.query(
    () => ['deployments', this.name(), this.dl.query()],
    () => this.s.api.get('/api/v1/projects/{p}/deployments', { params: { path: this.path(), query: this.dl.query() } }),
    () => (this.section === 'deployments' && !this.id()) || this.section === 'overview',
  );
  readonly detail = this.s.query(
    () => ['detail', this.name(), this.id()],
    () =>
      this.s.api.get('/api/v1/projects/{p}/deployments/{id}', { params: { path: { ...this.path(), id: this.id() } } }),
    () => !!this.id(),
  );
  readonly active = this.s.query(
    () => ['active', this.name(), this.project.data()?.active_deployment],
    () =>
      this.s.api.get('/api/v1/projects/{p}/deployments/{id}', {
        params: { path: { ...this.path(), id: this.project.data()!.active_deployment! } },
      }),
    () => !!this.project.data()?.active_deployment,
  );
  readonly previews = this.s.query(
    () => ['previews', this.name(), this.pl.query()],
    () => this.s.api.get('/api/v1/projects/{p}/previews', { params: { path: this.path(), query: this.pl.query() } }),
    () => this.section === 'previews' || this.section === 'overview',
  );
  readonly live = computed(() => this.previews.data()?.items.filter((v) => v.url) ?? []);
  readonly tabList = tabList;
  readonly tabTrigger = tabTrigger;
  readonly short = short;
  readonly size = size;
  readonly prod = viewChild<Access>('prod');
  readonly preview = viewChild<Access>('preview');
  readonly pr = viewChild<Access>('pr');
  // Per-project edit state; the component is reused when only :project changes.
  readonly prModel = signal({ number: '' });
  readonly prFields = form(this.prModel, (p) =>
    pattern(p.number, /^[1-9]\d{0,9}$/, { message: 'Enter a pull or merge request number.' }),
  );
  readonly number = computed(() => Number(this.prModel().number) || 0);
  readonly settingsModel = linkedSignal(() => ({ branch: this.project.data()?.production_branch ?? '' }));
  readonly settingsFields = form(this.settingsModel, (p) =>
    required(p.branch, { message: 'Enter a production branch.' }),
  );
  readonly ids = { branch: fieldId('branch'), number: fieldId('pr') };
  readonly resetOnProject = effect(() => {
    this.name();
    untracked(() => this.prModel.set({ number: '' }));
  });
  readonly override = this.s.query(
    () => ['override', this.name(), this.number()],
    () =>
      this.s.api.get('/api/v1/projects/{p}/previews/{n}/access', {
        params: { path: { ...this.path(), n: this.number() } },
      }),
    () => this.number() > 0,
  );
  readonly message = message;
  readonly warning = warning;
  readonly snippet = computed(() => {
    const type = this.s.forges.data()?.find((f) => f.host === this.project.data()?.forge)?.type;
    const server = this.s.info.data()?.public_url;
    if (type === 'gitlab')
      return (
        'include:\n  - component: $CI_SERVER_FQDN/acme/forge-pages-ci/deploy@0.5.0\n    inputs:\n      server: ' +
        server +
        '\n      dir: public\n      build_job: build'
      );
    if (type === 'github')
      return (
        'permissions:\n  id-token: write\n  contents: read\nsteps:\n  # Install and build before deploying\n  - uses: forge-pages/action@v0\n    with:\n      server: ' +
        server +
        '\n      dir: dist'
      );
    return 'git pages deploy --server ' + server + ' dist';
  });
  title(tab: string) {
    return tab.charAt(0).toUpperCase() + tab.slice(1);
  }
  url(tab: string) {
    return '/projects/' + this.name() + (tab === 'overview' ? '' : '/' + tab);
  }
  async rollback(d: Wire['Deployment']) {
    const a = this.active.data();
    if (
      await this.s.confirm(
        'Roll back ' + this.name() + ' production?',
        'Current #' +
          (a?.id ?? 'none') +
          ' ' +
          (a?.commit_sha ?? '') +
          ' → target #' +
          d.id +
          ' ' +
          (d.commit_sha ?? '') +
          '. This changes the live site.',
      )
    ) {
      this.s.write(
        this.s.api.post('/api/v1/projects/{p}/rollback', {
          params: { path: this.path() },
          body: { deployment_id: d.id },
        }),
      );
    }
  }
  async remove() {
    if (
      await this.s.confirm(
        'Delete project?',
        'All deployments, previews, credentials and domain bindings will be removed.',
        this.name(),
      )
    )
      this.s.write(
        this.s.api.delete('/api/v1/projects/{p}', { params: { path: this.path() } }),
        () => void this.s.router.navigate(['/projects']),
      );
  }
  async save() {
    const prod = this.prod()!,
      preview = this.preview()!,
      branch = this.settingsModel().branch.trim();
    if (
      (prod.value() || preview.value()) &&
      !(await this.s.confirm(
        'Change protection for ' + this.name() + '?',
        warning +
          ' Applies to production and existing previews following the changed defaults. Explicit PR overrides are exempt.',
      ))
    )
      return;
    const body = { production_branch: branch, production_access: prod.value(), preview_access: preview.value() };
    const fields = { ...passwordFields(prod, preview), invalid_branch: this.settingsFields.branch };
    prod.clearSecrets();
    preview.clearSecrets();
    this.s.write(
      this.s.api.patch('/api/v1/projects/{p}', { params: { path: this.path() }, body }),
      (v) => {
        prod.clear();
        preview.clear();
        credentials(this.s, v);
      },
      (e) => applyServerErrors(e, fields),
    );
  }
  async protect() {
    const n = this.number(),
      body = this.pr()?.value();
    if (
      body &&
      (await this.s.confirm('Update PR ' + n + ' of ' + this.name() + '?', warning + ' Inherit removes this override.'))
    ) {
      const fields = { ...passwordFields(this.pr()), invalid_preview: this.prFields.number };
      this.pr()?.clearSecrets();
      this.s.write(
        this.s.api.put('/api/v1/projects/{p}/previews/{n}/access', { params: { path: { ...this.path(), n } }, body }),
        (v) => {
          this.pr()?.clear();
          if (v.generated_password) this.s.secrets.set([['PR ' + n + ' password', v.generated_password]]);
        },
        (e) => applyServerErrors(e, fields),
      );
    }
  }
  async deletePreview(n: number) {
    if (
      await this.s.confirm(
        'Delete PR ' + n + ' preview of ' + this.name() + '?',
        'The site and its access override will be removed.',
      )
    )
      this.s.write(this.s.api.delete('/api/v1/projects/{p}/previews/{n}', { params: { path: { ...this.path(), n } } }));
  }
  recheck(domain: string) {
    this.s.write(
      this.s.api.post('/api/v1/projects/{p}/domain/recheck', { params: { path: this.path() }, body: { domain } }),
    );
  }
  retry(hostname: string) {
    this.s.write(this.s.api.post('/api/v1/tls/retry', { body: { hostname } }));
  }
}
export const routes: Routes = [
  { path: '', component: Projects },
  { path: 'register/new', component: Register },
  ...['overview', 'deployments', 'previews', 'domains', 'tokens', 'settings'].map((section) => ({
    path: section === 'overview' ? ':project' : ':project/' + section,
    component: Project,
    data: { section },
  })),
  { path: ':project/deployments/:id', component: Project, data: { section: 'deployments' } },
];
