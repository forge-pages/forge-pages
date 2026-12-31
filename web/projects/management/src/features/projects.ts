import { Component, inject } from '@angular/core';
import { DatePipe } from '@angular/common';
import { RouterLink, Routes } from '@angular/router';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideExternalLink, lucidePlus, lucideTriangleAlert } from '@ng-icons/lucide';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { Server } from '../core/server';
import { Session } from '../core/session';
import { listing, ListImports, oneOf, text } from '../core/list';
import { Select, type Option } from '../core/select';
import { Empty, ForgeLink, PageHeader, Status } from '../core/ui';
import { ForgeFilter, NamespaceFilter } from './filters';
import { Project } from './project';
import { needsAttention } from './project-shared';
import { Register } from './register';

// SimUI page header + data table: register action, toolbar filters, project table, pagination.
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    RouterLink,
    HlmButton,
    HlmTableImports,
    DatePipe,
    ListImports,
    ForgeFilter,
    NamespaceFilter,
    Empty,
    ForgeLink,
    PageHeader,
    Select,
    Status,
    NgIcon,
  ],
  providers: [provideIcons({ lucidePlus, lucideExternalLink, lucideTriangleAlert })],
  template: `
    <fp-page-header title="Projects">
      <p description>Sites published from your repositories.</p>
      <a actions hlmBtn routerLink="/projects/register/new"
        ><ng-icon name="lucidePlus" aria-hidden="true" />Register project</a
      >
    </fp-page-header>
    <fp-list [list]="list" [page]="projects.data()" [error]="projects.error()" placeholder="Search projects…">
      <fp-forge-filter filters [value]="list.query().forge" (changed)="list.change('forge', $event)" />
      <fp-namespace-filter filters [value]="list.query().namespace" (changed)="list.change('namespace', $event)" />
      <fp-select
        filters
        hideLabel
        class="flex-[1_1_9rem] sm:max-w-44"
        label="Access"
        [options]="accessOptions"
        [value]="list.query().access ?? ''"
        (valueChange)="list.change('access', $event)"
      />
      @if (projects.data()?.items?.length) {
        <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
          <table hlmTable>
            <thead hlmTHead>
              <tr hlmTr>
                <th hlmTh fpSort="name" [list]="list" class="ps-3">Project</th>
                <th hlmTh scope="col">Production</th>
                <th hlmTh scope="col">Access</th>
                <th hlmTh scope="col" class="text-end">Previews</th>
                <th hlmTh fpSort="updated_at" [list]="list">Updated</th>
                <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody hlmTBody>
              @for (p of projects.data()?.items; track p.name) {
                <tr hlmTr>
                  <td hlmTd class="min-w-44 ps-3 whitespace-normal">
                    <!-- The links are 24 px apart, the smallest target WCAG 2.2 allows. -->
                    <div class="grid justify-items-start gap-2">
                      <a class="font-medium" [routerLink]="['/projects', p.name]">{{ p.name }}</a>
                      <fp-forge-link
                        class="text-muted-foreground"
                        what="Repository"
                        [forge]="p.forge"
                        [url]="p.links.repository"
                        [text]="p.forge + '/' + p.repo"
                      />
                      @if (!p.namespace_enabled) {
                        <a
                          class="text-warning! inline-flex items-center gap-1"
                          [routerLink]="'/namespaces/' + p.namespace"
                          ><ng-icon name="lucideTriangleAlert" size="14" aria-hidden="true" />Namespace not enabled</a
                        >
                      }
                      @if (attention(p.domains)) {
                        <a
                          class="text-warning! inline-flex items-center gap-1"
                          [routerLink]="['/projects', p.name, 'domains']"
                          ><ng-icon name="lucideTriangleAlert" size="14" aria-hidden="true" />Check domains</a
                        >
                      }
                    </div>
                  </td>
                  <td hlmTd data-label="Production">
                    @if (p.active_deployment) {
                      <a [routerLink]="['/projects', p.name, 'deployments', p.active_deployment]"
                        >#{{ p.active_deployment }}</a
                      >
                    } @else {
                      <span class="text-muted-foreground">Not deployed</span>
                    }
                  </td>
                  <td hlmTd data-label="Access"><fp-status [value]="p.production_access?.effective" /></td>
                  <td hlmTd data-label="Previews" class="text-end tabular-nums">{{ p.previews }}</td>
                  <td hlmTd data-label="Updated" class="tabular-nums">{{ p.updated_at | date }}</td>
                  <td hlmTd class="pe-3 text-end">
                    @if (p.active_deployment) {
                      <a
                        hlmBtn
                        variant="ghost"
                        size="sm"
                        [href]="p.url"
                        target="_blank"
                        rel="noopener noreferrer"
                        [attr.aria-label]="'Open site of ' + p.name"
                        >Open<ng-icon name="lucideExternalLink" aria-hidden="true"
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
            @if (session.admin()) {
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
  private readonly server = inject(Server);
  readonly session = inject(Session);
  readonly list = listing(['name', 'updated_at'], {
    forge: text,
    namespace: text,
    access: oneOf('public', 'private', 'password'),
  });
  readonly accessOptions: Option[] = [
    { value: '', label: 'All access' },
    { value: 'public', label: 'Public' },
    { value: 'private', label: 'Private' },
    { value: 'password', label: 'Password' },
  ];
  readonly projects = this.server.query(
    () => ['projects', this.list.query()],
    () => this.server.api.get('/api/v1/projects', { params: { query: this.list.query() } }),
  );
  attention(domains: Parameters<typeof needsAttention>[0][] | undefined) {
    return !!domains?.some(needsAttention);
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
  { path: ':project/deployments/:id/files', component: Project, data: { section: 'files' } },
];
