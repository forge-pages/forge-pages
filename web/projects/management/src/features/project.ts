import { Component, computed, inject } from '@angular/core';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { toSignal } from '@angular/core/rxjs-interop';
import { NgIcon } from '@ng-icons/core';
import { HlmButton } from '@spartan-ng/helm/button';
import { Wire } from '@shared/api/client';
import { message, temporary } from '../core/errors';
import { RouteTabs } from '../core/route-tabs';
import { Read, Server } from '../core/server';
import { Alert, ForgeLink, Loading, PageHeader } from '../core/ui';
import { ProjectDeployments } from './project-deployments';
import { ProjectDomains } from './project-domains';
import { ProjectFiles } from './project-files';
import { ProjectOverview } from './project-overview';
import { ProjectPreviews } from './project-previews';
import { ProjectSettings } from './project-settings';
import { certificatePending, deploymentsRead, online, previewsRead, projectRead, projectUrl } from './project-shared';
import { Tokens } from './tokens';

// One project's pages (SimUI detail page): the header and tabs around the section the route names.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    Alert,
    ForgeLink,
    HlmButton,
    Loading,
    NgIcon,
    PageHeader,
    ProjectDeployments,
    ProjectDomains,
    ProjectFiles,
    ProjectOverview,
    ProjectPreviews,
    ProjectSettings,
    RouterLink,
    RouteTabs,
    Tokens,
  ],
  template: `
    @if (project.error()) {
      <fp-alert tone="error">{{ message(project.error()) }}</fp-alert>
    }
    <!-- While the server is unreachable the page and unsaved edits stay; after a refusal they go. -->
    @if (project.error() && !temporary(project.error())) {
    } @else if (project.data(); as p) {
      <!-- Recreate edit state per project; the route reuses this component across :project. -->
      @for (key of [name()]; track key) {
        <fp-page-header [title]="p.name">
          <fp-forge-link
            description
            what="Repository"
            [forge]="p.forge"
            [url]="p.links.repository"
            [text]="p.forge + '/' + p.repo"
          />
          <fp-forge-link actions button [forge]="p.forge" [url]="p.links.repository" text="Repository" />
          @if (p.active_deployment) {
            <a actions hlmBtn variant="outline" [href]="p.url" rel="noopener noreferrer" target="_blank"
              >Open site<ng-icon name="lucideExternalLink" aria-hidden="true"
            /></a>
          }
        </fp-page-header>
        <fp-route-tabs compact label="Project sections" [tabs]="tabs()" />
        @if (!p.namespace_enabled) {
          <fp-alert
            >Its namespace isn't enabled, so new deployments are blocked.
            <a [routerLink]="'/namespaces/' + p.namespace">Check namespace</a></fp-alert
          >
        }
        @switch (section) {
          @case ('overview') {
            <fp-project-overview [project]="p" />
          }
          @case ('deployments') {
            <fp-project-deployments [project]="p" [selected]="id()" />
          }
          @case ('files') {
            <fp-project-files [project]="p" [deployment]="id() ?? 0" />
          }
          @case ('previews') {
            <fp-project-previews [project]="p" />
          }
          @case ('domains') {
            <fp-project-domains [project]="p" />
          }
          @case ('tokens') {
            @if (p.capabilities.manage_tokens) {
              <fp-tokens [project]="p.name" />
            } @else {
              <fp-alert tone="error">You do not have permission to manage project tokens.</fp-alert>
            }
          }
          @case ('settings') {
            <fp-project-settings [project]="p" />
          }
        }
      }
    } @else if (!project.error()) {
      <fp-loading label="Loading project…" />
    }
  `,
})
export class Project {
  private readonly server = inject(Server);
  private readonly route = inject(ActivatedRoute);
  private readonly params = toSignal(this.route.params, { initialValue: this.route.snapshot.params });
  readonly section = this.route.snapshot.data['section'] as string;
  // Names are lower case and the server ignores case; queries and what writes change must use the same one.
  readonly name = computed<string>(() => this.params()['project'].toLowerCase());
  readonly id = computed(() => Number(this.params()['id']) || undefined);
  // Read again while a deployment, certificate or domain is still on its way; Domains does that for its own.
  readonly project = this.server.read(() => projectRead(this.server, this.name()), {
    poll: (p) =>
      !p.active_deployment ||
      [p.production_tls, p.preview_tls].some(certificatePending) ||
      (this.section !== 'domains' && !!p.domains?.some((d) => !d.verified || certificatePending(d.tls))),
    // A row of the project list has all of it except the warnings about a private repository. It may be out of date,
    // so only Overview shows it: the other sections edit the project or compare with it.
    seed: () =>
      this.section === 'overview'
        ? this.server.row<Wire['Project']>(['projects'], (p) => p.name === this.name())
        : undefined,
  });
  // What the sections show first.
  private readonly reads: Record<string, () => Read<unknown>[]> = {
    overview: () => [deploymentsRead(this.server, this.name()), previewsRead(this.server, this.name(), online)],
    deployments: () => [deploymentsRead(this.server, this.name())],
    previews: () => [previewsRead(this.server, this.name())],
  };
  readonly tabs = computed(() =>
    [
      'overview',
      'deployments',
      'previews',
      'domains',
      ...(this.project.data()?.capabilities.manage_tokens ? ['tokens'] : []),
      'settings',
    ].map((tab) => ({
      label: tab.charAt(0).toUpperCase() + tab.slice(1),
      url: projectUrl(this.name(), tab),
      active: tab === (this.section === 'files' ? 'deployments' : this.section),
      prefetch: () => this.server.prefetch(...(this.reads[tab]?.() ?? [])),
    })),
  );
  constructor() {
    // The section asks for its data once the project is there. Opened by its address, nothing of either is.
    if (!this.project.data() && !this.id() && !Object.keys(this.route.snapshot.queryParams).length)
      this.server.prefetch(...(this.reads[this.section]?.() ?? []));
  }
  readonly message = message;
  readonly temporary = temporary;
}
