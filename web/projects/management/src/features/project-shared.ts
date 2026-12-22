import { Component, inject, input } from '@angular/core';
import { Wire } from '@shared/api/client';
import { Server } from '../core/server';
import { Status } from '../core/ui';

export function projectUrl(name: string, tab: string) {
  return '/projects/' + name + (tab === 'overview' ? '' : '/' + tab);
}

// A certificate that is being requested, or failed and has another attempt scheduled.
export function certificatePending(tls: Wire['TLSStatus'] | undefined) {
  return tls?.state === 'pending' || (tls?.state === 'failed' && !!tls.next_attempt);
}

// A domain that doesn't resolve yet, or whose certificate failed or doesn't renew.
export function needsAttention(d: { verified?: boolean; tls?: { last_error?: string; renewal_error?: string } }) {
  return !d.verified || !!d.tls?.last_error || !!d.tls?.renewal_error;
}

// The names the server tries for a repository's project (spec 4.2): "<repo>", then "<repo>-<owner>" if that is
// taken. A name that is too long is undefined: the server shortens it.
export function defaultNames(repo: string) {
  const [, ...path] = repo.trim().split('/').filter(Boolean);
  if (path.length < 2) return [];
  const label = (parts: string[]) => {
    const name = parts
      .join('-')
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, '-')
      .replace(/^-|-$/g, '');
    return name.length > 63 ? undefined : name || 'p';
  };
  path.reverse();
  return [label(path.slice(0, 1)), label(path)];
}

// One deployment; nothing while there is no id. Call it where inject() works.
export function deploymentQuery(name: () => string, id: () => number | undefined) {
  const server = inject(Server);
  return server.query(
    () => ['project', name(), 'deployment', id()],
    () => server.api.get('/api/v1/projects/{p}/deployments/{id}', { params: { path: { p: name(), id: id() ?? 0 } } }),
    () => !!id(),
  );
}

// What production serves now.
export function activeDeployment(project: () => Wire['Project']) {
  return deploymentQuery(
    () => project().name,
    () => project().active_deployment,
  );
}

// An access mode and where it comes from.
@Component({
  selector: 'fp-access-mode',
  imports: [Status],
  host: { class: 'contents' },
  template: `
    <fp-status [value]="access()?.effective" />
    <span class="text-muted-foreground">{{
      access()?.configured === 'inherit' ? 'server default' : 'set for this project'
    }}</span>
  `,
})
export class AccessMode {
  readonly access = input<Wire['EnvironmentAccess']>();
}
