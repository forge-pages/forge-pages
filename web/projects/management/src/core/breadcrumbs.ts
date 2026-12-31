import { Component, input } from '@angular/core';
import { HlmBreadcrumbImports } from '@spartan-ng/helm/breadcrumb';

export type Crumb = { label: string; url: string | null };

const labels: Record<string, string> = {
  projects: 'Projects',
  namespaces: 'Namespaces',
  account: 'Account',
  admin: 'Administration',
  register: 'Register',
  new: 'New project',
  deployments: 'Deployments',
  files: 'Files',
  previews: 'Previews',
  domains: 'Domains',
  tokens: 'Tokens',
  settings: 'Settings',
  identities: 'Identities',
  sessions: 'Sessions',
  accounts: 'Accounts',
  invites: 'Invites',
  tls: 'TLS',
  help: 'Help',
  about: 'About',
};

// Breadcrumbs name fixed sections and link to every ancestor that is a page of its own.
export function breadcrumbs(path: string): Crumb[] {
  const parts = path.split('/').filter(Boolean);
  return parts.map((part, i) => {
    const url = '/' + parts.slice(0, i + 1).join('/');
    const page =
      i < parts.length - 1 &&
      url !== '/admin' &&
      url !== '/projects/register' &&
      !(parts[0] === 'namespaces' && i === 1);
    const fixed =
      i === 0 || (parts[0] !== 'namespaces' && !(parts[0] === 'projects' && i === 1 && part !== 'register'));
    return { label: (fixed && labels[part]) || decodeURIComponent(part), url: page ? url : null };
  });
}

@Component({
  selector: 'fp-breadcrumbs',
  imports: [HlmBreadcrumbImports],
  template: `
    <nav hlmBreadcrumb aria-label="Breadcrumb">
      <ol hlmBreadcrumbList class="flex-nowrap">
        @for (c of crumbs(); track $index) {
          @if (!$first) {
            <li hlmBreadcrumbSeparator class="hidden md:block"></li>
          }
          <!-- Narrow screens have room for the page itself; its ancestors are in the navigation. -->
          <li hlmBreadcrumbItem [class]="$last ? 'min-w-0' : 'hidden shrink-0 md:inline-flex'">
            @if (c.url) {
              <a hlmBreadcrumbLink [link]="c.url">{{ c.label }}</a>
            } @else if ($last) {
              <span hlmBreadcrumbPage class="truncate">{{ c.label }}</span>
            } @else {
              <span>{{ c.label }}</span>
            }
          </li>
        }
      </ol>
    </nav>
  `,
})
export class Breadcrumbs {
  readonly crumbs = input.required<Crumb[]>();
}
