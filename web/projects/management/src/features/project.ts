import {
  Component,
  computed,
  effect,
  inject,
  LOCALE_ID,
  linkedSignal,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { DatePipe, formatDate, NgTemplateOutlet } from '@angular/common';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { toSignal } from '@angular/core/rxjs-interop';
import { FormField, form } from '@angular/forms/signals';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideArrowRight,
  lucideCheck,
  lucideCopy,
  lucideExternalLink,
  lucideRefreshCw,
  lucideTrash2,
  lucideUndo2,
} from '@ng-icons/lucide';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInput } from '@spartan-ng/helm/input';
import { HlmInputGroupImports } from '@spartan-ng/helm/input-group';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { HlmTooltipImports } from '@spartan-ng/helm/tooltip';
import { Wire } from '@shared/api/client';
import { applyServerErrors, branchName, Fields, fieldId } from '../core/forms';
import { listing, ListImports } from '../core/list';
import { State, message, temporary } from '../core/state';
import { RouteTabs } from '../core/route-tabs';
import { Alert, Empty, Facts, Loading, PageHeader, Status, short, size } from '../core/ui';
import { Access, consequences, credentials, passwordFields, sessionsNote } from './access';
import { deploySnippet } from './ci-snippets';
import { PreviewAccess } from './preview-access';
import { Tokens } from './tokens';

// A certificate that is being requested, or failed and has another attempt scheduled.
function waiting(tls: Wire['TLSStatus'] | undefined) {
  return tls?.state === 'pending' || (tls?.state === 'failed' && !!tls.next_attempt);
}

// One project's pages: overview, deployments, previews, domains, tokens and settings (SimUI detail page).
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
    NgTemplateOutlet,
    ListImports,
    Access,
    PreviewAccess,
    Tokens,
    RouteTabs,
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
      lucideRefreshCw,
      lucideTrash2,
      lucideUndo2,
    }),
  ],
  templateUrl: 'project.html',
})
export class Project {
  readonly s = inject(State);
  private readonly locale = inject(LOCALE_ID);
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
      [p.production_tls, p.preview_tls].some(waiting) ||
      (this.section !== 'domains' && !!p.domains?.some((d) => !d.verified || waiting(d.tls))),
  );
  readonly dns = this.s.query(
    () => ['domain', this.name()],
    () => this.s.api.get('/api/v1/projects/{p}/domain', { params: { path: this.path() } }),
    () => this.section === 'domains',
    (v) => v.domains.some((d) => !d.verified || waiting(d.tls)),
  );
  readonly tabs = computed(() =>
    [
      'overview',
      'deployments',
      'previews',
      'domains',
      ...(this.project.data()?.capabilities?.manage_tokens ? ['tokens'] : []),
      'settings',
    ].map((tab) => ({
      label: tab.charAt(0).toUpperCase() + tab.slice(1),
      url: this.url(tab),
      active: tab === this.section,
    })),
  );
  readonly dl = listing(['created_at', 'id', 'status', 'environment']);
  readonly pl = listing(['number', 'expires_at']);
  readonly deployments = this.s.query(
    () => ['deployments', this.name(), this.dl.query()],
    () => this.s.api.get('/api/v1/projects/{p}/deployments', { params: { path: this.path(), query: this.dl.query() } }),
    () => (this.section === 'deployments' && !this.id()) || this.section === 'overview',
    () => !this.project.data()?.active_deployment, // until the first deployment, like the project itself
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
  // Who can read the site and what a change would affect; only people who can change it need that.
  readonly access = this.s.query(
    () => ['access', this.name()],
    () => this.s.api.get('/api/v1/projects/{p}/access', { params: { path: this.path() } }),
    () => this.section === 'settings' && !!this.project.data()?.capabilities?.update,
  );
  readonly deployed = computed(() => this.previews.data()?.items.filter((v) => v.url) ?? []);
  readonly warnings = computed(() => {
    const p = this.project.data();
    return [...new Set([...(p?.production_access?.warnings ?? []), ...(p?.preview_access?.warnings ?? [])])];
  });
  readonly short = short;
  readonly size = size;
  readonly prod = viewChild<Access>('prod');
  readonly preview = viewChild<Access>('preview');
  // The preview whose access is being edited: a number, or 'any' to enter one.
  readonly protecting = signal<number | 'any' | undefined>(undefined);
  // Edits last until the project or its saved branch changes, not until the next refetch.
  private readonly savedBranch = computed(() => this.project.data()?.production_branch ?? '');
  readonly settingsModel = linkedSignal(() => ({ branch: this.savedBranch() }));
  readonly settingsFields = form(this.settingsModel, (p) => branchName(p.branch));
  readonly ids = { branch: fieldId('branch') };
  readonly resetOnProject = effect(() => {
    this.name();
    untracked(() => this.protecting.set(undefined));
  });
  readonly message = message;
  readonly temporary = temporary;
  readonly snippet = computed(() =>
    deploySnippet(
      this.s.forges.data()?.find((f) => f.host === this.project.data()?.forge)?.type,
      this.s.info.data()?.public_url ?? location.origin,
    ),
  );
  url(tab: string) {
    return '/projects/' + this.name() + (tab === 'overview' ? '' : '/' + tab);
  }
  // Compares what production serves with the chosen deployment.
  async rollback(d: Wire['Deployment']) {
    const describe = (v: Wire['Deployment']) =>
      ['#' + v.id, short(v.commit_sha), formatDate(v.created_at, 'MMM d, y, HH:mm', this.locale), v.files + ' files']
        .filter(Boolean)
        .join(' · ');
    const current = this.active.data(),
      id = this.project.data()?.active_deployment;
    if (
      !(await this.s.confirm(
        'Roll back ' + this.name() + ' production?',
        (current ? 'Now: ' + describe(current) : id ? 'Now: #' + id : 'Production serves nothing now.') +
          '\nThen: ' +
          describe(d),
      ))
    )
      return;
    void this.s.write(
      this.s.api.post('/api/v1/projects/{p}/rollback', {
        params: { path: this.path() },
        body: { deployment_id: d.id },
      }),
      () => 'Production serves #' + d.id + ' now.',
    );
  }
  async remove() {
    if (
      await this.s.confirm(
        'Delete project?',
        'All deployments, previews, credentials and domain bindings will be removed.',
        { name: this.name() },
      )
    )
      this.s.write(this.s.api.delete('/api/v1/projects/{p}', { params: { path: this.path() } }), () => {
        void this.s.router.navigate(['/projects']);
        return 'Deleted ' + this.name() + '.';
      });
  }
  async save() {
    const prod = this.prod()!,
      preview = this.preview()!,
      branch = this.settingsModel().branch.trim();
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
      !(await this.s.confirm('Change access of ' + this.name() + '?', [...lines, sessionsNote].join('\n')))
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
  async deletePreview(n: number) {
    if (
      await this.s.confirm(
        'Delete PR ' + n + ' preview of ' + this.name() + '?',
        'The site, its own access setting and tokens restricted to it will be removed.',
        { danger: true },
      )
    )
      this.s.write(
        this.s.api.delete('/api/v1/projects/{p}/previews/{n}', { params: { path: { ...this.path(), n } } }),
        () => 'Deleted the preview of PR ' + n + '.',
      );
  }
  recheck(domain: string) {
    this.s.write(
      this.s.api.post('/api/v1/projects/{p}/domain/recheck', { params: { path: this.path() }, body: { domain } }),
      (v) =>
        v.domains.find((d) => d.domain === domain)?.verified
          ? domain + ' is verified.'
          : 'Checked ' + domain + '. Its DNS records are not complete yet.',
    );
  }
  retry(hostname: string) {
    this.s.write(
      this.s.api.post('/api/v1/tls/retry', { body: { hostname } }),
      () => 'Retrying the certificate for ' + hostname + '.',
    );
  }
}
