import { Component, computed, inject, input } from '@angular/core';
import { DatePipe } from '@angular/common';
import { RouterLink } from '@angular/router';
import { NgIcon } from '@ng-icons/core';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { Wire } from '@shared/api/client';
import { Copy } from '../core/clipboard';
import { current, message } from '../core/errors';
import { Server } from '../core/server';
import { Alert, Facts, ForgeLink, pullLabel, Status } from '../core/ui';
import { deploySnippet } from './ci-snippets';
import {
  AccessMode,
  activeDeployment,
  DeployedBy,
  DeploymentLink,
  needsAttention,
  OpenPreview,
  projectUrl,
} from './project-shared';

// What production serves, what needs attention, and the latest deployments and previews.
// i(lucideGitBranch)
@Component({
  selector: 'fp-project-overview',
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    AccessMode,
    Alert,
    Copy,
    DatePipe,
    DeployedBy,
    DeploymentLink,
    Facts,
    ForgeLink,
    HlmButton,
    HlmCardImports,
    HlmTableImports,
    NgIcon,
    OpenPreview,
    RouterLink,
    Status,
  ],
  template: `
    @for (d of project().domains; track d.domain) {
      @if (needsAttention(d)) {
        <fp-alert
          ><a [routerLink]="url('domains')">Check DNS and TLS for {{ d.domain }}</a></fp-alert
        >
      }
    }
    @for (note of warnings(); track note) {
      <fp-alert>{{ note }}</fp-alert>
    }
    @for (t of [project().production_tls, project().preview_tls]; track $index) {
      @if (t?.last_error || t?.renewal_error) {
        <fp-alert title="Certificate for {{ t?.hostname }}">{{ t?.last_error || t?.renewal_error }}</fp-alert>
      }
    }
    @if (!project().active_deployment) {
      <section hlmCard>
        <div hlmCardHeader>
          <h2 hlmCardTitle>No deployment yet</h2>
          <p hlmCardDescription>Publish the first one from CI.</p>
          <div hlmCardAction>
            <a
              hlmBtn
              variant="outline"
              size="sm"
              href="https://github.com/forge-pages/forge-pages/blob/main/docs/guides/ci.md"
              >CI setup guide<ng-icon name="lucideExternalLink" aria-hidden="true"
            /></a>
          </div>
        </div>
        <div hlmCardContent>
          <ol class="grid list-decimal grid-cols-[minmax(0,1fr)] gap-3 ps-5">
            <li>Build your static files in CI.</li>
            <li>
              Identify the project in <code>forge-pages.yml</code> with <code>name: {{ project().name }}</code
              >.
            </li>
            <li>
              Publish the output directory:
              <div class="bg-muted mt-2 flex items-start gap-1 pe-1.5">
                <pre class="min-w-0 flex-1 overflow-x-auto p-3" tabindex="0" aria-label="CI example">{{
                  snippet()
                }}</pre>
                <button
                  hlmBtn
                  variant="ghost"
                  size="icon-sm"
                  class="mt-1.5"
                  aria-label="Copy CI example"
                  [fpCopy]="snippet()"
                ></button>
              </div>
            </li>
          </ol>
        </div>
      </section>
    }
    <section hlmCard>
      <div hlmCardHeader>
        <h2 hlmCardTitle>Production</h2>
      </div>
      <div hlmCardContent>
        <dl fpFacts>
          <dt>URL</dt>
          <dd>
            @if (project().active_deployment) {
              <a [href]="project().url" target="_blank" rel="noopener noreferrer"
                ><code translate="no">{{ project().url }}</code></a
              >
            } @else {
              <code class="text-muted-foreground" translate="no">{{ project().url }}</code>
            }
          </dd>
          <dt>Access</dt>
          <dd class="flex flex-wrap items-center gap-2">
            <fp-access-mode [access]="project().production_access" />
            @if (project().capabilities.update) {
              <a [routerLink]="url('settings')">Change</a>
            }
          </dd>
          <dt>Preview access</dt>
          <dd class="flex flex-wrap items-center gap-2">
            <fp-access-mode [access]="project().preview_access" />
          </dd>
          <dt>Active deployment</dt>
          <!-- Wrapped lines keep their links 24 px apart, the smallest target WCAG 2.2 allows. -->
          <dd class="flex flex-wrap gap-2">
            @if (current(active); as a) {
              <fp-deployment-link [project]="project()" [deployment]="a" />
              <span class="text-muted-foreground">{{ a.created_at | date }}</span>
              <fp-deployed-by [project]="project()" [deployment]="a" />
            } @else if (project().active_deployment) {
              <a [routerLink]="[url('deployments'), project().active_deployment]">#{{ project().active_deployment }}</a>
            } @else {
              <span class="text-muted-foreground">None yet</span>
            }
            @if (active.error()) {
              <span class="text-muted-foreground">{{ message(active.error()) }}</span>
            }
          </dd>
          <dt>Branch</dt>
          <dd>
            <code
              ><fp-forge-link
                what="Branch"
                icon="lucideGitBranch"
                [forge]="project().forge"
                [url]="project().links.production_branch"
                [text]="project().production_branch"
            /></code>
          </dd>
          @if (project().namespace; as namespace) {
            <dt>Namespace</dt>
            <dd>
              <fp-forge-link
                what="Namespace"
                [forge]="project().forge"
                [url]="project().links.namespace"
                [text]="namespace"
              />
            </dd>
          }
        </dl>
      </div>
    </section>
    @if (deployments.error() || previews.error(); as error) {
      <fp-alert tone="error">{{ message(error) }}</fp-alert>
    }
    @if (current(deployments)?.items?.length) {
      <section hlmCard>
        <div hlmCardHeader>
          <h2 hlmCardTitle>Recent deployments</h2>
          <div hlmCardAction>
            <a hlmBtn variant="outline" size="sm" [routerLink]="url('deployments')"
              >View all<ng-icon name="lucideArrowRight" aria-hidden="true"
            /></a>
          </div>
        </div>
        <div hlmTableContainer class="border-t">
          <table hlmTable>
            <thead hlmTHead>
              <tr hlmTr>
                <th hlmTh scope="col" class="ps-4">Deployment</th>
                <th hlmTh scope="col">Environment</th>
                <th hlmTh scope="col">Status</th>
                <th hlmTh scope="col" class="pe-4">Created</th>
              </tr>
            </thead>
            <tbody hlmTBody>
              @for (d of current(deployments)?.items?.slice(0, 5); track d.id) {
                <tr hlmTr>
                  <td hlmTd class="ps-4">
                    <fp-deployment-link [project]="project()" [deployment]="d" />
                    @if (d.id === project().active_deployment) {
                      <fp-status value="active" label="Live" />
                    }
                  </td>
                  <td hlmTd data-label="Environment">{{ d.environment }}</td>
                  <td hlmTd data-label="Status"><fp-status [value]="d.status" /></td>
                  <td hlmTd data-label="Created" class="pe-4 tabular-nums">{{ d.created_at | date }}</td>
                </tr>
              }
            </tbody>
          </table>
        </div>
      </section>
    }
    @if (deployed().length) {
      <section hlmCard>
        <div hlmCardHeader>
          <h2 hlmCardTitle class="flex items-center gap-2">
            Active previews <fp-status [value]="'' + project().previews" />
          </h2>
          <div hlmCardAction>
            <a hlmBtn variant="outline" size="sm" [routerLink]="url('previews')"
              >All previews and overrides<ng-icon name="lucideArrowRight" aria-hidden="true"
            /></a>
          </div>
        </div>
        <div hlmTableContainer class="border-t">
          <table hlmTable>
            <thead hlmTHead>
              <tr hlmTr>
                <th hlmTh scope="col" class="ps-4">Preview</th>
                <th hlmTh scope="col">Access</th>
                <th hlmTh scope="col">Expires</th>
                <th hlmTh scope="col" class="pe-4 text-end"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody hlmTBody>
              @for (v of deployed().slice(0, 5); track v.number) {
                <tr hlmTr>
                  <td hlmTd class="ps-4">
                    @let pull = pullLabel(v.number);
                    <fp-forge-link
                      [forge]="project().forge"
                      [url]="v.pull_request_url"
                      [text]="pull.text"
                      [icon]="pull.icon"
                    />
                  </td>
                  <td hlmTd data-label="Access"><fp-status [value]="v.access?.effective" /></td>
                  <td hlmTd data-label="Expires" class="tabular-nums">{{ v.expires_at | date }}</td>
                  <td hlmTd class="pe-4 text-end"><fp-open-preview [preview]="v" /></td>
                </tr>
              }
            </tbody>
          </table>
        </div>
      </section>
    }
  `,
})
export class ProjectOverview {
  private readonly server = inject(Server);
  readonly project = input.required<Wire['Project']>();
  private readonly path = computed(() => ({ p: this.project().name }));
  readonly active = activeDeployment(this.project);
  readonly deployments = this.server.query(
    () => ['project', this.project().name, 'deployments', {}],
    () => this.server.api.get('/api/v1/projects/{p}/deployments', { params: { path: this.path() } }),
    () => true,
    () => !this.project().active_deployment, // until the first deployment, like the project itself
  );
  readonly previews = this.server.query(
    () => ['project', this.project().name, 'previews', { deployed: true }],
    () =>
      this.server.api.get('/api/v1/projects/{p}/previews', {
        params: { path: this.path(), query: { deployed: true } },
      }),
  );
  readonly deployed = computed(() => current(this.previews)?.items ?? []);
  readonly warnings = computed(() => {
    const { production_access, preview_access } = this.project();
    return [...new Set([...(production_access?.warnings ?? []), ...(preview_access?.warnings ?? [])])];
  });
  readonly snippet = computed(() =>
    deploySnippet(this.server.forges.data()?.find((f) => f.host === this.project().forge)?.type, this.server.url()),
  );
  readonly message = message;
  readonly current = current;
  readonly needsAttention = needsAttention;
  readonly pullLabel = pullLabel;
  url(tab: string) {
    return projectUrl(this.project().name, tab);
  }
}
