import { Component, computed, inject, input, LOCALE_ID } from '@angular/core';
import { DatePipe, formatDate } from '@angular/common';
import { RouterLink } from '@angular/router';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideUndo2 } from '@ng-icons/lucide';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { HlmTooltipImports } from '@spartan-ng/helm/tooltip';
import { Wire } from '@shared/api/client';
import { Confirm } from '../core/confirm';
import { current, message } from '../core/errors';
import { listing, ListImports } from '../core/list';
import { Server } from '../core/server';
import { Alert, Empty, Facts, Loading, short, size, Status } from '../core/ui';
import { activeDeployment, deploymentQuery, projectUrl } from './project-shared';

// Every deployment of a project, or one of them; an earlier production deployment can go live again.
@Component({
  selector: 'fp-project-deployments',
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    Alert,
    DatePipe,
    Empty,
    Facts,
    HlmButton,
    HlmCardImports,
    HlmTableImports,
    HlmTooltipImports,
    ListImports,
    Loading,
    NgIcon,
    RouterLink,
    Status,
  ],
  providers: [provideIcons({ lucideUndo2 })],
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
              <dt>Ref</dt>
              <dd>
                <code translate="no">{{ d.ref }}</code>
              </dd>
              <dt>Commit</dt>
              <dd>
                <code translate="no">{{ d.commit_sha }}</code>
              </dd>
              <dt>Created by</dt>
              <dd translate="no">{{ d.created_by }}</dd>
              <dt>Created</dt>
              <dd>{{ d.created_at | date }}</dd>
              <dt>Contents</dt>
              <dd>{{ d.files }} {{ d.files === 1 ? 'file' : 'files' }} · {{ size(d.bytes) }}</dd>
            </dl>
          </div>
        </section>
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
                  <th hlmTh scope="col" class="text-end">Size</th>
                  <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
                </tr>
              </thead>
              <tbody hlmTBody>
                @for (d of deployments.data()?.items; track d.id) {
                  <tr hlmTr>
                    <td hlmTd class="ps-3">
                      <a [routerLink]="[url('deployments'), d.id]" [hlmTooltip]="d.commit_sha ?? ''"
                        >#{{ d.id }} {{ short(d.commit_sha) }}</a
                      >
                    </td>
                    <td hlmTd data-label="Environment">{{ d.environment }}</td>
                    <td hlmTd data-label="Status"><fp-status [value]="d.status" /></td>
                    <td hlmTd data-label="Ref" class="md:max-lg:hidden">
                      <code translate="no">{{ d.ref }}</code>
                    </td>
                    <td hlmTd data-label="Created" class="tabular-nums">
                      <div class="grid">
                        {{ d.created_at | date }}
                        <span class="text-muted-foreground" translate="no">{{ d.created_by }}</span>
                      </div>
                    </td>
                    <td hlmTd data-label="Size" class="text-end tabular-nums">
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
  readonly short = short;
  readonly size = size;
  url(tab: string) {
    return projectUrl(this.project().name, tab);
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
    if (!(await this.confirm.ask('Roll back ' + name + ' production?', now + '\nThen: ' + describe(d)))) return;
    void this.server.write(
      this.server.api.post('/api/v1/projects/{p}/rollback', {
        params: { path: { p: name } },
        body: { deployment_id: d.id },
      }),
      { changes: [['project', name], ['projects']], done: () => 'Production serves #' + d.id + ' now.' },
    );
  }
}
