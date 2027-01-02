import { Component, computed, inject, input } from '@angular/core';
import { RouterLink } from '@angular/router';
import { NgIcon } from '@ng-icons/core';
import { HlmButton } from '@spartan-ng/helm/button';
import { Wire } from '@shared/api/client';
import type { paths } from '@shared/api/schema';
import { Read, Server } from '../core/server';
import { ForgeLink, runLabel, short, Status } from '../core/ui';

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

// What the pages of a project read. Links to them read it ahead (Server.prefetch).
type Query<P extends 'deployments' | 'previews'> = NonNullable<
  paths[`/api/v1/projects/{p}/${P}`]['get']['parameters']['query']
>;
export function projectRead({ api }: Server, name: string) {
  return {
    key: ['project', name],
    lists: ['projects'],
    request: () => api.get('/api/v1/projects/{p}', { params: { path: { p: name } } }),
  } satisfies Read<Wire['Project']>;
}
export function deploymentsRead({ api }: Server, name: string, query: Query<'deployments'> = { page: 1 }) {
  return {
    key: ['project', name, 'deployments', query],
    request: () => api.get('/api/v1/projects/{p}/deployments', { params: { path: { p: name }, query } }),
  } satisfies Read<unknown>;
}
export function previewsRead({ api }: Server, name: string, query: Query<'previews'> = { page: 1 }) {
  return {
    key: ['project', name, 'previews', query],
    request: () => api.get('/api/v1/projects/{p}/previews', { params: { path: { p: name }, query } }),
  } satisfies Read<unknown>;
}
// Overview lists the previews that are online.
export const online = { deployed: true };

// One deployment; nothing while there is no id. Call it where inject() works.
export function deploymentQuery(name: () => string, id: () => number | undefined) {
  const server = inject(Server);
  return server.read(
    () => ({
      key: ['project', name(), 'deployment', id()],
      lists: ['project', name(), 'deployments'],
      request: () =>
        server.api.get('/api/v1/projects/{p}/deployments/{id}', { params: { path: { p: name(), id: id() ?? 0 } } }),
    }),
    {
      enabled: () => !!id(),
      // A list has all of it except the address of its site.
      seed: () => server.row<Wire['Deployment']>(['project', name(), 'deployments'], (d) => d.id === id()),
    },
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

// A deployment's number, which opens its detail, and its commit on the forge.
@Component({
  selector: 'fp-deployment-link',
  imports: [ForgeLink, RouterLink],
  host: { class: 'inline-flex items-baseline gap-2 whitespace-nowrap' },
  template: `
    <a [routerLink]="[url(), deployment().id]">#{{ deployment().id }}</a>
    @if (deployment().commit_sha; as sha) {
      <code
        ><fp-forge-link
          what="Commit"
          [forge]="project().forge"
          [url]="deployment().links.commit"
          [text]="short(sha)"
          [full]="sha"
      /></code>
    }
  `,
})
export class DeploymentLink {
  readonly project = input.required<Wire['Project']>();
  readonly deployment = input.required<Wire['Deployment']>();
  readonly url = computed(() => projectUrl(this.project().name, 'deployments'));
  readonly short = short;
}

// The project token of "token:<id>", or the subject of "oidc:<subject>", a CI identity token.
export function creator(by: string) {
  const [, kind, value] = by.match(/^(token|oidc):(.+)$/) ?? [];
  return kind === 'token' ? { token: value } : { subject: value, other: kind ? undefined : by };
}

// Who made a deployment whose CI run doesn't name a person.
@Component({
  selector: 'fp-creator',
  imports: [RouterLink],
  template: `
    @if (by().token; as token) {
      @if (project().capabilities.manage_tokens) {
        <a [routerLink]="url()">Project token #{{ token }}</a>
      } @else {
        Project token #{{ token }}
      }
    } @else if (by().subject; as subject) {
      CI identity <span translate="no">{{ subject }}</span>
    } @else {
      <span translate="no">{{ by().other }}</span>
    }
  `,
})
export class Creator {
  readonly project = input.required<Wire['Project']>();
  readonly deployment = input.required<Wire['Deployment']>();
  readonly by = computed(() => creator(this.deployment().created_by));
  readonly url = computed(() => projectUrl(this.project().name, 'tokens'));
}

// Who made a deployment, in one line: "by alice in Pages #128". Without an actor the CI identity or project token.
@Component({
  selector: 'fp-deployed-by',
  imports: [Creator, ForgeLink],
  host: { class: 'text-muted-foreground' },
  template: `
    by
    @if (actor(); as actor) {
      <fp-forge-link what="User" [forge]="project().forge" [url]="deployment().links.actor" [text]="actor" />
    } @else {
      <fp-creator [project]="project()" [deployment]="deployment()" />
    }
    @if (run(); as run) {
      in <fp-forge-link what="CI run" [forge]="project().forge" [url]="deployment().links.run" [text]="run" />
    }
  `,
})
export class DeployedBy {
  readonly project = input.required<Wire['Project']>();
  readonly deployment = input.required<Wire['Deployment']>();
  readonly actor = computed(() => this.deployment().ci?.actor);
  readonly run = computed(() => {
    const { ci } = this.deployment();
    return [ci?.workflow, runLabel(ci)].filter(Boolean).join(' ');
  });
}

// The site of a preview; its number leads to the pull request instead.
@Component({
  selector: 'fp-open-preview',
  imports: [HlmButton, NgIcon],
  template: `
    <a
      hlmBtn
      variant="ghost"
      size="sm"
      [href]="preview().url"
      target="_blank"
      rel="noopener noreferrer"
      [attr.aria-label]="'Open preview of PR ' + preview().number"
      >Open preview<ng-icon name="lucideExternalLink" aria-hidden="true"
    /></a>
  `,
})
export class OpenPreview {
  readonly preview = input.required<Wire['Preview']>();
}
