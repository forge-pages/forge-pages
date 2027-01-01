import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import { Component, inject, input } from '@angular/core';
import { DatePipe } from '@angular/common';
import { NgIcon } from '@ng-icons/core';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmInputGroupImports } from '@spartan-ng/helm/input-group';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { Wire } from '@shared/api/client';
import { Clipboard, Copy } from '../core/clipboard';
import { message } from '../core/errors';
import { Server } from '../core/server';
import { Session } from '../core/session';
import { Alert, Empty, Facts, Status } from '../core/ui';
import { certificatePending } from './project-shared';

// Custom domains: the DNS records to create, whether they are verified, and their certificates.
// i(lucideGlobe)
@Component({
  selector: 'fp-project-domains',
  host: { class: 'grid min-w-0 gap-5' },
  imports: [
    HlmDropdownMenuImports,
    Alert,
    Copy,
    DatePipe,
    Empty,
    Facts,
    HlmButton,
    HlmCardImports,
    HlmInputGroupImports,
    HlmTableImports,
    NgIcon,
    Status,
  ],
  template: `
    @if (project().domains?.length) {
      <p class="text-muted-foreground text-xs">
        Domains are listed in <code>forge-pages.yml</code>. Edit it and deploy production to change them.
      </p>
    }
    @if (dns.error()) {
      <fp-alert tone="error">{{ message(dns.error()) }}</fp-alert>
    }
    @if (dns.data()?.domains?.length && dns.data()?.server_addresses?.length) {
      <section hlmCard>
        <div hlmCardHeader>
          <h2 hlmCardTitle>Server addresses</h2>
          <p hlmCardDescription>Point apex records here when a CNAME is not possible.</p>
        </div>
        <div hlmCardContent class="grid max-w-xl gap-2">
          @for (address of dns.data()?.server_addresses; track address) {
            <div hlmInputGroup>
              <input
                hlmInputGroupInput
                readonly
                class="font-mono"
                translate="no"
                aria-label="Server address"
                [value]="address"
              />
              <div hlmInputGroupAddon align="inline-end">
                <button hlmInputGroupButton [fpCopy]="address">Copy</button>
              </div>
            </div>
          }
        </div>
      </section>
    }
    @for (d of dns.data()?.domains ?? project().domains; track d.domain) {
      <section hlmCard>
        <div hlmCardHeader>
          <h2 hlmCardTitle class="flex flex-wrap items-center gap-2">
            <span translate="no">{{ d.domain }}</span>
            @if (d.primary) {
              <fp-status value="Primary" />
            }
            <fp-status
              [value]="d.verified ? 'verified' : 'awaiting verification'"
              [label]="d.verified ? 'DNS verified' : 'DNS awaiting verification'"
            />
          </h2>
          @if (!d.verified) {
            <p hlmCardDescription>Create these records at your DNS provider.</p>
          }
          @if (project().capabilities.update) {
            <div hlmCardAction>
              <button hlmBtn variant="outline" size="sm" (click)="recheck(d.domain)">
                <ng-icon name="lucideRefreshCw" aria-hidden="true" />Recheck DNS
              </button>
            </div>
          }
        </div>
        @if (d.last_error) {
          <div hlmCardContent>
            <fp-alert tone="error">{{ d.last_error }}</fp-alert>
          </div>
        }
        <div hlmTableContainer class="border-y">
          <table hlmTable>
            <thead hlmTHead>
              <tr hlmTr>
                <th hlmTh scope="col" class="ps-4">Name</th>
                <th hlmTh scope="col">Type</th>
                <th hlmTh scope="col">Value</th>
                <th hlmTh scope="col" class="pe-4 text-end"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody hlmTBody>
              @for (record of records(d); track record.type) {
                <tr hlmTr>
                  <td hlmTd data-label="Name" class="ps-4">
                    <code translate="no">{{ record.name }}</code><button
                      hlmBtn
                      variant="ghost"
                      size="sm"
                      [fpCopy]="record.name"
                      copyLabel="DNS name"
                    >
                      Copy name
                    </button>
                  </td>
                  <td hlmTd data-label="Type">{{ record.type }}</td>
                  <td hlmTd data-label="Value">
                    <code translate="no">{{ record.value }}</code><button
                      hlmBtn
                      variant="ghost"
                      size="sm"
                      [fpCopy]="record.value"
                      copyLabel="DNS value"
                    >
                      Copy value
                    </button>
                  </td>
                  <td hlmTd class="pe-4 text-end">
                    <button
                      hlmBtn
                      size="icon-sm"
                      variant="ghost"
                      align="end"
                      [hlmDropdownMenuTrigger]="more"
                      [attr.aria-label]="'Actions for record ' + record.type + ' ' + record.name"
                    >
                      <ng-icon name="lucideEllipsis" aria-hidden="true" /></button
                    ><ng-template #more
                      ><div hlmDropdownMenu>
                        <button
                          hlmDropdownMenuItem
                          (triggered)="
                            clipboard.copy(record.name + ' ' + record.type + ' ' + record.value, 'DNS record')
                          "
                        >
                          Copy record
                        </button>
                      </div></ng-template
                    >
                  </td>
                </tr>
              }
            </tbody>
          </table>
        </div>
        @if (d.tls; as t) {
          <div hlmCardContent class="grid gap-4">
            <dl fpFacts>
              <dt>TLS</dt>
              <dd><fp-status [value]="t.state" /></dd>
              <dt>Expires</dt>
              <dd>{{ (t.expires_at | date) || 'Unknown' }}</dd>
              <dt>Next attempt</dt>
              <dd>{{ (t.next_attempt | date) || 'Unscheduled' }}</dd>
            </dl>
            @if (t.last_error || t.renewal_error) {
              <fp-alert>{{ t.last_error }} {{ t.renewal_error }}</fp-alert>
            }
            @if (session.admin() && d.verified && (t.last_error || t.renewal_error)) {
              <div>
                <button hlmBtn variant="outline" size="sm" (click)="retry(t.hostname)">
                  <ng-icon name="lucideRefreshCw" aria-hidden="true" />Retry TLS
                </button>
              </div>
            }
          </div>
        }
      </section>
    } @empty {
      <fp-empty icon="lucideGlobe" title="No custom domains"
        >Add domains to <code>forge-pages.yml</code> and redeploy to serve this site on your own hostnames.
        <a links href="https://github.com/forge-pages/forge-pages/blob/main/docs/guides/custom-domains.md"
          >Custom domain guide</a
        >
      </fp-empty>
    }
  `,
})
export class ProjectDomains {
  private readonly server = inject(Server);
  readonly clipboard = inject(Clipboard);
  readonly session = inject(Session);
  readonly project = input.required<Wire['Project']>();
  readonly dns = this.server.query(
    () => ['project', this.project().name, 'domains'],
    () => this.server.api.get('/api/v1/projects/{p}/domain', { params: { path: { p: this.project().name } } }),
    () => true,
    (v) => v.domains.some((d) => !d.verified || certificatePending(d.tls)),
  );
  readonly message = message;
  records(d: Wire['Domain']) {
    return [
      { name: d.domain, type: 'CNAME', value: d.cname_target },
      { name: d.txt_record, type: 'TXT', value: d.txt_value },
    ];
  }
  recheck(domain: string) {
    const { name } = this.project();
    void this.server.write(
      this.server.api.post('/api/v1/projects/{p}/domain/recheck', { params: { path: { p: name } }, body: { domain } }),
      {
        changes: [['project', name], ['projects'], ['certificates']],
        done: (v) =>
          v.domains.find((d) => d.domain === domain)?.verified
            ? domain + ' is verified.'
            : 'Checked ' + domain + '. Its DNS records are not complete yet.',
      },
    );
  }
  retry(hostname: string) {
    void this.server.write(this.server.api.post('/api/v1/tls/retry', { body: { hostname } }), {
      changes: [['project', this.project().name], ['certificates']],
      done: () => 'Retrying the certificate for ' + hostname + '.',
    });
  }
}
