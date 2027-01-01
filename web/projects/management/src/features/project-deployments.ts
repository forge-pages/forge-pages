import { HlmCollapsibleImports } from '@spartan-ng/helm/collapsible';
import { Component, computed, inject, input, LOCALE_ID } from '@angular/core';
import { DatePipe, formatDate } from '@angular/common';
import { RouterLink } from '@angular/router';
import { NgIcon } from '@ng-icons/core';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { Wire } from '@shared/api/client';
import { Confirm } from '../core/confirm';
import { current, message } from '../core/errors';
import { listing, ListImports } from '../core/list';
import { Server } from '../core/server';
import {
  Alert,
  Empty,
  Facts,
  ForgeLink,
  Loading,
  pullLabel,
  refLabel,
  runLabel,
  short,
  size,
  Status,
} from '../core/ui';
import { activeDeployment, Creator, DeployedBy, DeploymentLink, deploymentQuery } from './project-shared';

// Every deployment of a project, or one of them; an earlier production deployment can go live again.
// i(lucideRocket)
@Component({
  selector: 'fp-project-deployments',
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    HlmCollapsibleImports,
    Alert,
    Creator,
    DatePipe,
    DeployedBy,
    DeploymentLink,
    Empty,
    Facts,
    ForgeLink,
    HlmButton,
    HlmCardImports,
    HlmTableImports,
    ListImports,
    Loading,
    NgIcon,
    RouterLink,
    Status,
  ],
  template: `
    @if (selected()) {
      @if (shown(); as d) {
        <section hlmCard>
          <div hlmCardHeader>
            <h2 hlmCardTitle class="flex items-center gap-2">
              Deployment #{{ d.id }} <fp-status [value]="d.status" />
            </h2>
            @if (d.capabilities.rollback) {
              <div hlmCardAction>
                <button hlmBtn size="sm" (click)="rollback(d)">
                  <ng-icon name="lucideUndo2" aria-hidden="true" />Roll back
                </button>
              </div>
            }
          </div>
          <div hlmCardContent>
            <dl fpFacts>
              <dt>Environment</dt>
              <dd>{{ d.environment }}</dd>
              @if (pull(d); as pull) {
                <dt>Pull request</dt>
                <dd>
                  <fp-forge-link
                    [forge]="project().forge"
                    [url]="d.links.pull_request"
                    [text]="pull.text"
                    [icon]="pull.icon"
                  />
                </dd>
              }
              @if (d.ref) {
                @let ref = refLabel(d.ref);
                <dt>Ref</dt>
                <dd class="flex flex-wrap gap-x-2">
                  <code
                    ><fp-forge-link
                      [forge]="project().forge"
                      [url]="d.links.ref"
                      [what]="ref.what"
                      [text]="ref.text"
                      [icon]="ref.icon"
                  /></code>
                  @if (ref.text !== d.ref) {
                    <code class="text-muted-foreground" translate="no">{{ d.ref }}</code>
                  }
                </dd>
              }
              @if (d.commit_sha) {
                <dt>Commit</dt>
                <dd>
                  <code
                    ><fp-forge-link
                      what="Commit"
                      [forge]="project().forge"
                      [url]="d.links.commit"
                      [text]="d.commit_sha"
                  /></code>
                </dd>
              }
              @if (runLabel(d.ci); as run) {
                <dt>CI run</dt>
                <dd>
                  <fp-forge-link what="CI run" [forge]="project().forge" [url]="d.links.run" [text]="run" />
                </dd>
              }
              @if (d.ci?.workflow; as workflow) {
                <dt>Workflow</dt>
                <dd>
                  <fp-forge-link what="Workflow" [forge]="project().forge" [url]="d.links.workflow" [text]="workflow" />
                </dd>
              }
              @if (d.ci?.actor; as actor) {
                <dt>Triggered by</dt>
                <dd>
                  <fp-forge-link what="User" [forge]="project().forge" [url]="d.links.actor" [text]="actor" />
                </dd>
              }
              @if (!d.ci) {
                <dt>Created by</dt>
                <dd><fp-creator [project]="project()" [deployment]="d" /></dd>
              }
              <dt>Created</dt>
              <dd>{{ d.created_at | date }}</dd>
              <dt>Contents</dt>
              <dd class="flex flex-wrap items-center gap-x-3 gap-y-2">
                {{ d.files }} {{ d.files === 1 ? 'file' : 'files' }} · {{ size(d.bytes) }}
                @if (d.capabilities.view_files) {
                  <a
                    hlmBtn
                    variant="outline"
                    size="sm"
                    [routerLink]="['/projects', project().name, 'deployments', d.id, 'files']"
                  >
                    <ng-icon name="lucideFolderOpen" aria-hidden="true" />Browse files
                  </a>
                }
              </dd>
            </dl>
          </div>
        </section>
        @if (d.ci; as ci) {
          <section hlmCard hlmCollapsible>
            <div hlmCardHeader>
              <h2 hlmCardTitle>
                <button hlmBtn variant="outline" hlmCollapsibleTrigger>
                  CI identity <ng-icon name="lucideChevronDown" aria-hidden="true" />
                </button>
              </h2>
              <p hlmCardDescription>What the CI identity token of this deployment proved.</p>
            </div>
            <div hlmCardContent hlmCollapsibleContent>
              <dl fpFacts>
                @if (ci.issuer) {
                  <dt>Issuer</dt>
                  <dd>
                    <code translate="no">{{ ci.issuer }}</code>
                  </dd>
                }
                @if (ci.subject) {
                  <dt>Subject</dt>
                  <dd>
                    <code translate="no">{{ ci.subject }}</code>
                  </dd>
                }
                @if (ci.event) {
                  <dt>Event</dt>
                  <dd>
                    <code translate="no">{{ ci.event }}</code>
                  </dd>
                }
              </dl>
            </div>
          </section>
        }
      } @else if (!detail.error()) {
        <fp-loading label="Loading deployment…" />
      }
      @if (detail.error()) {
        <fp-alert tone="error">{{ message(detail.error()) }}</fp-alert>
      }
    } @else {
      <fp-list
        [list]="list"
        [page]="deployments.data()"
        [error]="deployments.error()"
        placeholder="Search deployments…"
      >
        @if (deployments.data()?.items?.length) {
          <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
            <table hlmTable>
              <thead hlmTHead>
                <tr hlmTr>
                  <th hlmTh fpSort="id" [list]="list" class="ps-3">Deployment</th>
                  <th hlmTh fpSort="environment" [list]="list">Environment</th>
                  <th hlmTh fpSort="status" [list]="list">Status</th>
                  <th hlmTh scope="col" class="md:max-lg:hidden">Ref</th>
                  <th hlmTh fpSort="created_at" [list]="list">Created</th>
                  <th hlmTh scope="col" class="text-end md:max-xl:hidden">Size</th>
                  <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
                </tr>
              </thead>
              <tbody hlmTBody>
                @for (d of deployments.data()?.items; track d.id) {
                  <tr hlmTr>
                    <td hlmTd class="ps-3">
                      <fp-deployment-link [project]="project()" [deployment]="d" />
                      <div class="hidden md:max-xl:grid text-xs text-muted-foreground">
                        @if (d.ref) {
                          <code class="lg:hidden whitespace-normal break-all">{{ refLabel(d.ref).text }}</code>
                        }
                        <span>{{ size(d.bytes) }} · {{ d.files }} files</span>
                      </div>
                    </td>
                    <td hlmTd data-label="Environment">{{ d.environment }}</td>
                    <td hlmTd data-label="Status"><fp-status [value]="d.status" /></td>
                    <td hlmTd data-label="Ref" class="min-w-24 whitespace-normal md:max-lg:hidden">
                      @if (d.ref) {
                        @let ref = refLabel(d.ref);
                        <code
                          ><fp-forge-link
                            [forge]="project().forge"
                            [url]="d.links.ref"
                            [what]="ref.what"
                            [text]="ref.text"
                            [icon]="ref.icon"
                            [full]="d.ref"
                        /></code>
                      }
                    </td>
                    <td hlmTd data-label="Created" class="min-w-44 whitespace-normal tabular-nums">
                      <div class="grid">
                        {{ d.created_at | date }}
                        <fp-deployed-by [project]="project()" [deployment]="d" />
                      </div>
                    </td>
                    <td hlmTd data-label="Size" class="text-end tabular-nums md:max-xl:hidden">
                      <div class="grid">
                        {{ size(d.bytes) }}
                        <span class="text-muted-foreground">{{ d.files }} {{ d.files === 1 ? 'file' : 'files' }}</span>
                      </div>
                    </td>
                    <td hlmTd class="pe-3 text-end">
                      @if (d.capabilities.rollback) {
                        <button hlmBtn variant="outline" size="sm" (click)="rollback(d)">
                          <ng-icon name="lucideUndo2" aria-hidden="true" />Roll back
                        </button>
                      }
                    </td>
                  </tr>
                }
              </tbody>
            </table>
          </div>
        } @else {
          <fp-empty icon="lucideRocket" title="No deployments yet"
            >Deployments from CI or the <code>git pages</code> CLI appear here.</fp-empty
          >
        }
      </fp-list>
    }
  `,
})
export class ProjectDeployments {
  private readonly server = inject(Server);
  private readonly confirm = inject(Confirm);
  private readonly locale = inject(LOCALE_ID);
  readonly project = input.required<Wire['Project']>();
  // The deployment to show instead of the list.
  readonly selected = input<number>();
  readonly list = listing(['created_at', 'id', 'status', 'environment']);
  readonly deployments = this.server.query(
    () => ['project', this.project().name, 'deployments', this.list.query()],
    () =>
      this.server.api.get('/api/v1/projects/{p}/deployments', {
        params: { path: { p: this.project().name }, query: this.list.query() },
      }),
    () => !this.selected(),
    () => !this.project().active_deployment, // until the first deployment, like the project itself
  );
  readonly detail = deploymentQuery(() => this.project().name, this.selected);
  readonly shown = computed(() => current(this.detail));
  readonly active = activeDeployment(this.project);
  readonly message = message;
  readonly refLabel = refLabel;
  readonly runLabel = runLabel;
  readonly size = size;
  // The pull request of a preview. GitLab's ref names the branch instead.
  pull(d: Wire['Deployment']) {
    const number = d.environment.match(/^pr-(\d+)$/)?.[1];
    return number ? pullLabel(+number) : undefined;
  }
  // Compares what production serves with the chosen deployment.
  async rollback(d: Wire['Deployment']) {
    const { name, active_deployment: id } = this.project();
    const describe = (v: Wire['Deployment']) =>
      ['#' + v.id, short(v.commit_sha), formatDate(v.created_at, 'MMM d, y, HH:mm', this.locale), v.files + ' files']
        .filter(Boolean)
        .join(' · ');
    const active = current(this.active);
    const now = active ? 'Now: ' + describe(active) : id ? 'Now: #' + id : 'Production serves nothing now.';
    if (
      !(await this.confirm.ask(
        'Roll back production',
        'Roll back ' + name + ' production?',
        now + '\nThen: ' + describe(d),
      ))
    )
      return;
    void this.server.write(
      this.server.api.post('/api/v1/projects/{p}/rollback', {
        params: { path: { p: name } },
        body: { deployment_id: d.id },
      }),
      { changes: [['project', name], ['projects']], done: () => 'Production serves #' + d.id + ' now.' },
    );
  }
}
