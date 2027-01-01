import { Component, computed, inject } from '@angular/core';
import { DatePipe } from '@angular/common';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { NgIcon } from '@ng-icons/core';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { listing, ListImports } from '../core/list';
import { current, message } from '../core/errors';
import { Server } from '../core/server';
import { Alert, Empty, Facts, PageHeader, Status } from '../core/ui';

// SimUI page header + data table, or one certificate as a detail card.
// i(lucideShieldCheck)
@Component({
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    ListImports,
    RouterLink,
    HlmButton,
    HlmTableImports,
    HlmCardImports,
    DatePipe,
    Empty,
    PageHeader,
    Facts,
    Status,
    Alert,
    NgIcon,
  ],
  template: `
    <fp-page-header title="Managed certificates">
      <p description>Certificates this server requests and renews for its hostnames and custom domains.</p>
    </fp-page-header>
    @if (server.info.error() || (host && tls.error()); as error) {
      <fp-alert tone="error">{{ message(error) }}</fp-alert>
    }
    @if (!server.info.data()?.managed_tls) {
      @if (server.info.isSuccess()) {
        <fp-empty icon="lucideShieldCheck" title="Managed certificates are disabled"
          >This server doesn't request certificates itself.</fp-empty
        >
      }
    } @else if (host) {
      @for (t of rows(); track t.hostname) {
        <section hlmCard>
          <div hlmCardHeader>
            <h2 hlmCardTitle class="flex flex-wrap items-center gap-2">
              <span translate="no">{{ t.hostname }}</span><fp-status [value]="t.state" />
            </h2>
            @if (t.last_error || t.renewal_error) {
              <div hlmCardAction>
                @if (t.next_attempt) {
                  <p class="text-xs">Automatic retry {{ t.next_attempt | date }}</p>
                }
                <button hlmBtn variant="outline" size="sm" (click)="retry(t.hostname)">
                  <ng-icon name="lucideRefreshCw" aria-hidden="true" />Retry TLS
                </button>
              </div>
            }
          </div>
          <div hlmCardContent class="grid gap-4">
            <dl fpFacts>
              <dt>Kind</dt>
              <dd>{{ kinds[t.kind ?? ''] ?? '' }}</dd>
              <dt>Project</dt>
              <dd>
                @if (t.project) {
                  <a [routerLink]="['/projects', t.project, 'domains']">{{ t.project }}</a>
                } @else {
                  <span class="text-muted-foreground">None</span>
                }
              </dd>
              <dt>Expires</dt>
              <dd>{{ (t.expires_at | date) || 'Unknown' }}</dd>
              @if (!t.last_error && !t.renewal_error) {
                <dt>Next attempt</dt>
                <dd>{{ (t.next_attempt | date) || 'Unscheduled' }}</dd>
              }
            </dl>
            @if (t.last_error || t.renewal_error) {
              <details class="wrap-anywhere">
                <summary class="cursor-pointer font-medium">
                  {{ t.renewal_error ? 'Renewal failed' : 'Issuance failed' }} · Show details
                </summary>
                <fp-alert>{{ t.last_error }} {{ t.renewal_error }}</fp-alert>
              </details>
            }
          </div>
        </section>
      } @empty {
        @if (tls.isSuccess()) {
          <fp-empty icon="lucideShieldCheck" title="No certificate for this hostname"
            >This server doesn't manage a certificate for {{ host }}.</fp-empty
          >
        }
      }
    } @else {
      <fp-list [list]="list" [page]="tls.data()" [error]="tls.error()" placeholder="Search hostnames…">
        @if (rows()?.length) {
          <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
            <table hlmTable>
              <thead hlmTHead>
                <tr hlmTr>
                  <th hlmTh fpSort="hostname" [list]="list" class="ps-3">Hostname</th>
                  <th hlmTh fpSort="state" [list]="list">State</th>
                  <th hlmTh fpSort="project" [list]="list">Project</th>
                  <th hlmTh scope="col">Expires</th>
                  <th hlmTh scope="col">Next attempt</th>
                  <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
                </tr>
              </thead>
              <tbody hlmTBody>
                @for (t of rows(); track t.hostname) {
                  <tr hlmTr>
                    <td hlmTd class="ps-3 whitespace-normal">
                      <div class="grid gap-0.5">
                        <a class="font-medium" translate="no" [routerLink]="['/admin/tls', t.hostname]">{{
                          t.hostname
                        }}</a>
                        <span class="text-muted-foreground">{{ kinds[t.kind ?? ''] ?? '' }}</span>
                        @if (t.last_error || t.renewal_error) {
                          <span class="text-destructive inline-flex items-start gap-1"
                            ><ng-icon
                              name="lucideTriangleAlert"
                              size="14"
                              class="mt-px shrink-0"
                              aria-hidden="true"
                            /><a [routerLink]="['/admin/tls', t.hostname]">{{
                              t.renewal_error ? 'Renewal failed' : 'Issuance failed'
                            }}</a></span
                          >
                        }
                      </div>
                    </td>
                    <td hlmTd data-label="State"><fp-status [value]="t.state" /></td>
                    <td hlmTd data-label="Project">
                      @if (t.project) {
                        <a [routerLink]="['/projects', t.project, 'domains']">{{ t.project }}</a>
                      } @else {
                        <span class="text-muted-foreground">None</span>
                      }
                    </td>
                    <td hlmTd data-label="Expires" class="tabular-nums">{{ (t.expires_at | date) || 'Unknown' }}</td>
                    <td hlmTd data-label="Next attempt" class="tabular-nums">
                      {{ (t.next_attempt | date) || 'Unscheduled' }}
                    </td>
                    <td hlmTd class="pe-3 text-end">
                      @if (t.last_error || t.renewal_error) {
                        <button hlmBtn variant="outline" size="sm" (click)="retry(t.hostname)">
                          <ng-icon name="lucideRefreshCw" aria-hidden="true" />Retry TLS
                        </button>
                      }
                    </td>
                  </tr>
                }
              </tbody>
            </table>
          </div>
        } @else {
          <fp-empty icon="lucideShieldCheck" title="No managed certificates yet"
            >Certificates appear here once the server requests them for its hostnames and custom domains.</fp-empty
          >
        }
      </fp-list>
    }
  `,
})
export class TLS {
  readonly server = inject(Server);
  readonly message = message;
  readonly list = listing(['hostname', 'state', 'project']);
  readonly kinds: Record<string, string> = {
    server: 'Server certificate (API host, base domain and production sites)',
    previews: 'Preview wildcard',
    domain: 'Custom domain',
  };
  readonly host = inject(ActivatedRoute).snapshot.paramMap.get('host');
  readonly tls = this.server.query(
    () => ['certificates', this.host, this.list.query()],
    () =>
      this.server.api.get('/api/v1/tls', {
        params: { query: this.host ? { hostname: this.host } : this.list.query() },
      }),
    () => !!this.server.info.data()?.managed_tls,
    (v) => v.items.some((t) => t.state === 'pending' || !!t.next_attempt),
  );
  // While the server is unreachable what was loaded stays; after a refusal it goes.
  readonly rows = computed(() => current(this.tls)?.items);
  retry(hostname: string) {
    void this.server.write(this.server.api.post('/api/v1/tls/retry', { body: { hostname } }), {
      changes: [['certificates'], ['project']],
      done: () => 'Retrying the certificate for ' + hostname + '.',
    });
  }
}
