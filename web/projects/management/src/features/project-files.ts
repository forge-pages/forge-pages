import { Copy } from '../core/clipboard';
import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import { Component, computed, effect, inject, input, untracked } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { NgIcon } from '@ng-icons/core';
import { catchError, map, throwError } from 'rxjs';
import { HlmBreadcrumbImports } from '@spartan-ng/helm/breadcrumb';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { Wire } from '@shared/api/client';
import { current, errorCode, message } from '../core/errors';
import { Focus } from '../core/focus';
import { exact, listing, ListImports } from '../core/list';
import { Server } from '../core/server';
import { Alert, Empty, Loading, size, Status } from '../core/ui';
import { FilePreview, preview, previewRange, readableError } from './file-preview';
import { deploymentQuery, projectUrl } from './project-shared';

// The folders above a path, each with its own path, and the last part itself.
export function pathParts(path: string) {
  const names = path.split('/').filter(Boolean);
  return names.map((name, i) => ({ name, path: names.slice(0, i + 1).join('/') }));
}

// The address of a file on its site. The site answers with its own redirects and access rules.
export function siteFile(site: string, path: string) {
  return site + '/' + path.split('/').map(encodeURIComponent).join('/');
}

// The files of one deployment. The URL has the open folder in `path` and the open file in `file`.
// i(lucideRocket, lucideFolder, lucideFile, lucideFolderOpen)
@Component({
  selector: 'fp-project-files',
  host: { class: 'grid min-w-0 gap-4' },
  imports: [
    Copy,
    HlmDropdownMenuImports,
    Alert,
    Empty,
    FilePreview,
    HlmBreadcrumbImports,
    HlmButton,
    HlmTableImports,
    ListImports,
    Loading,
    NgIcon,
    RouterLink,
    Status,
  ],
  template: `
    @if (gone()) {
      <fp-empty icon="lucideRocket" title="This deployment no longer exists"
        >A newer deployment may have replaced it. Production keeps a few earlier ones, a preview only its latest.
        <a actions hlmBtn [routerLink]="deploymentsUrl()">Open deployments</a>
      </fp-empty>
    } @else if (detail.error() && !shown()) {
      <fp-alert tone="error">{{ message(detail.error()) }}</fp-alert>
    } @else if (shown(); as d) {
      <h2 class="flex flex-wrap items-center gap-2 text-base font-semibold">
        Files of deployment #{{ d.id }} <fp-status [value]="d.status" />
        <span class="text-muted-foreground text-xs font-normal">{{ d.environment }}</span>
      </h2>
      @if (!d.capabilities.view_files) {
        <fp-alert tone="error">You need write permission on the repository to see the files of a deployment.</fp-alert>
      } @else {
        <nav
          hlmBreadcrumb
          class="flex flex-wrap items-center gap-3 [&_a]:inline-flex [&_a]:min-h-6 [&_a]:items-center"
          aria-label="Folder"
        >
          <ol hlmBreadcrumbList>
            <li hlmBreadcrumbItem>
              @if (parts().length) {
                <a hlmBreadcrumbLink [link]="[]" [queryParams]="folder(null)" queryParamsHandling="merge">All files</a>
              } @else {
                <span hlmBreadcrumbPage>All files</span>
              }
            </li>
            @if (parts().length > 3) {
              <li hlmBreadcrumbSeparator></li>
              <li hlmBreadcrumbItem>
                <button
                  hlmBtn
                  variant="ghost"
                  size="icon-sm"
                  aria-label="Parent folders"
                  [hlmDropdownMenuTrigger]="folders"
                >
                  …</button
                ><ng-template #folders
                  ><div hlmDropdownMenu>
                    @for (parent of parts().slice(0, -2); track parent.path) {
                      <a
                        hlmDropdownMenuItem
                        [routerLink]="[]"
                        [queryParams]="folder(parent.path)"
                        queryParamsHandling="merge"
                        >{{ parent.name }}</a
                      >
                    }
                  </div></ng-template
                >
              </li>
            }
            @for (part of parts().length > 3 ? parts().slice(-2) : parts(); track part.path) {
              <li hlmBreadcrumbSeparator></li>
              <li hlmBreadcrumbItem class="min-w-0" translate="no">
                @if ($last) {
                  <span hlmBreadcrumbPage class="break-all">{{ part.name }}</span>
                } @else {
                  <a
                    hlmBreadcrumbLink
                    class="break-all"
                    [link]="[]"
                    [queryParams]="folder(part.path)"
                    queryParamsHandling="merge"
                    >{{ part.name }}</a
                  >
                }
              </li>
            }
          </ol>
          @if (file() || list.query().path; as path) {
            <button hlmBtn size="sm" variant="ghost" [fpCopy]="path" copyLabel="path">Copy path</button>
          }
        </nav>
        @if (file(); as path) {
          @if (content.error()) {
            <fp-alert tone="error">{{ message(content.error()) }}</fp-alert>
          }
          @if (opened(); as file) {
            <fp-file-preview
              [path]="path"
              [file]="file"
              [download]="contentUrl()"
              [site]="d.site_url ? siteFile(d.site_url, path) : undefined"
            />
          } @else if (!content.error()) {
            <fp-loading label="Loading file…" />
          }
        } @else {
          <fp-list [list]="list" [page]="files.data()" [error]="files.error()" placeholder="Search this folder…">
            @if (files.data()?.items?.length) {
              <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
                <table hlmTable>
                  <thead hlmTHead>
                    <tr hlmTr>
                      <th hlmTh fpSort="name" [list]="list" class="ps-3">Name</th>
                      <th hlmTh fpSort="size" [list]="list" class="pe-3">Size</th>
                    </tr>
                  </thead>
                  <tbody hlmTBody>
                    @for (f of files.data()?.items; track f.path) {
                      <tr hlmTr>
                        <td hlmTd class="w-full ps-3 whitespace-normal">
                          <a
                            class="text-link inline-flex items-start gap-2 hover:underline"
                            [routerLink]="[]"
                            [queryParams]="f.type === 'directory' ? folder(f.path) : { file: f.path }"
                            queryParamsHandling="merge"
                          >
                            <ng-icon
                              class="mt-0.5 shrink-0"
                              [name]="f.type === 'directory' ? 'lucideFolder' : 'lucideFile'"
                              aria-hidden="true"
                            />
                            <span class="break-all" translate="no">{{ f.name }}</span>
                            @if (f.type === 'directory') {
                              <span class="sr-only">(folder)</span>
                            }
                          </a>
                        </td>
                        <td hlmTd data-label="Size" class="pe-3 tabular-nums">
                          {{ f.type === 'directory' ? '–' : size(f.size) }}
                        </td>
                      </tr>
                    }
                  </tbody>
                </table>
              </div>
            } @else {
              <fp-empty icon="lucideFolderOpen" title="This folder is empty">It has no files or folders.</fp-empty>
            }
          </fp-list>
        }
      }
    } @else {
      <fp-loading label="Loading deployment…" />
    }
  `,
})
export class ProjectFiles {
  private readonly server = inject(Server);
  private readonly http = inject(HttpClient);
  private readonly route = inject(ActivatedRoute);
  private readonly focus = inject(Focus);
  private readonly params = toSignal(this.route.queryParams, { initialValue: this.route.snapshot.queryParams });
  readonly project = input.required<Wire['Project']>();
  readonly deployment = input.required<number>();
  readonly list = listing(['name', 'size'], {}, { path: exact });
  readonly file = computed(() => {
    const file = this.params()['file'];
    return typeof file === 'string' ? exact(file) : undefined;
  });
  readonly parts = computed(() => pathParts(this.file() ?? this.list.query().path ?? ''));
  readonly detail = deploymentQuery(() => this.project().name, this.deployment);
  readonly shown = computed(() => current(this.detail));
  private readonly allowed = computed(() => !!this.shown()?.capabilities.view_files);
  // The folder is not among the parameters at the end: another folder must not show the rows of this one.
  readonly files = this.server.query(
    () => [...this.key(), 'files', this.list.query().path, this.list.query()],
    () =>
      this.server.api.get('/api/v1/projects/{p}/deployments/{id}/files', {
        params: { path: { p: this.project().name, id: this.deployment() }, query: this.list.query() },
      }),
    () => this.allowed() && !this.file(),
  );
  readonly contentUrl = computed(
    () =>
      `/api/v1/projects/${this.project().name}/deployments/${this.deployment()}/files/content?path=` +
      encodeURIComponent(this.file() ?? ''),
  );
  readonly content = this.server.query(
    () => [...this.key(), 'content', this.file()],
    () => {
      const path = this.file() ?? '';
      // The typed client is for JSON; this reads bytes and a response header.
      return this.http
        .get(this.contentUrl(), {
          headers: { Range: previewRange(path) },
          responseType: 'arraybuffer',
          observe: 'response',
        })
        .pipe(
          map((r) => preview(path, r.body, r.headers.get('Content-Range'))),
          catchError((e) => throwError(() => readableError(e))),
        );
    },
    () => this.allowed() && !!this.file(),
  );
  readonly opened = computed(() => current(this.content));
  readonly gone = computed(() =>
    [this.detail, this.files, this.content].some((q) => errorCode(q.error()) === 'deployment_not_found'),
  );
  readonly deploymentsUrl = computed(() => projectUrl(this.project().name, 'deployments'));
  readonly message = message;
  readonly siteFile = siteFile;
  readonly size = size;
  constructor() {
    // Opening a folder or file removes the link that had the focus.
    let first = true;
    effect(() => {
      this.parts();
      if (!first) untracked(() => this.focus.restore(null));
      first = false;
    });
  }
  private key() {
    return ['project', this.project().name, 'deployment', this.deployment()] as const;
  }
  // Opens a folder: the page and search belong to the one before.
  folder(path: string | null) {
    return { path, file: null, page: null, q: null };
  }
}
