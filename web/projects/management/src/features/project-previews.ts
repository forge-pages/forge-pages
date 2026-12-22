import { Component, computed, inject, input, signal } from '@angular/core';
import { DatePipe } from '@angular/common';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { Wire } from '@shared/api/client';
import { Confirm } from '../core/confirm';
import { listing, ListImports } from '../core/list';
import { Server } from '../core/server';
import { Alert, Empty, Status } from '../core/ui';
import { PreviewAccess } from './preview-access';

// The previews of pull and merge requests: who can read each one, and deleting them early.
@Component({
  selector: 'fp-project-previews',
  host: { class: 'grid min-w-0 gap-5' },
  imports: [Alert, DatePipe, Empty, HlmButton, HlmTableImports, ListImports, PreviewAccess, Status],
  template: `
    <fp-list [list]="list" [page]="previews.data()" [error]="previews.error()" placeholder="Search previews…">
      @if (project().capabilities?.rollback) {
        <button actions hlmBtn variant="outline" class="sm:ms-auto" (click)="protecting.set('any')">
          Set access for a PR
        </button>
      }
      @for (note of warnings(); track note) {
        <fp-alert>{{ note }}</fp-alert>
      }
      @if (previews.data()?.items?.length) {
        <div hlmTableContainer class="bg-card ring-foreground/10 ring-1">
          <table hlmTable>
            <thead hlmTHead>
              <tr hlmTr>
                <th hlmTh fpSort="number" [list]="list" class="ps-3">Preview</th>
                <th hlmTh scope="col">Access</th>
                <th hlmTh fpSort="expires_at" [list]="list" class="max-md:hidden">Expires</th>
                <th hlmTh scope="col" class="pe-3 text-end"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody hlmTBody>
              @for (v of previews.data()?.items; track v.number) {
                <tr hlmTr>
                  <td hlmTd class="ps-3">
                    <div class="grid justify-items-start">
                      @if (v.url) {
                        <a [href]="v.url" target="_blank" rel="noopener noreferrer">PR {{ v.number }}</a>
                      } @else {
                        <span>PR {{ v.number }}</span>
                        <span class="text-muted-foreground">Not deployed yet</span>
                      }
                      <span class="text-muted-foreground md:hidden">until {{ v.expires_at | date: 'mediumDate' }}</span>
                    </div>
                  </td>
                  <td hlmTd>
                    <div class="grid justify-items-start gap-0.5">
                      <fp-status [value]="v.access?.effective" />
                      <span class="text-muted-foreground">{{ v.access?.source ? sources[v.access.source] : '' }}</span>
                    </div>
                  </td>
                  <td hlmTd class="tabular-nums max-md:hidden">{{ v.expires_at | date }}</td>
                  <td hlmTd class="pe-3">
                    <div class="flex flex-wrap justify-end gap-2">
                      @if (v.capabilities?.manage_access) {
                        <button hlmBtn variant="outline" size="sm" (click)="protecting.set(v.number)">
                          Edit access
                        </button>
                      }
                      @if (v.capabilities?.delete) {
                        <button hlmBtn variant="destructive" size="sm" (click)="deletePreview(v.number)">Delete</button>
                      }
                    </div>
                  </td>
                </tr>
              }
            </tbody>
          </table>
        </div>
      } @else {
        <fp-empty icon="lucideGitPullRequest" title="No previews yet"
          >Pull and merge requests deployed from CI appear here. Deleting a preview or letting it expire also removes
          its own access setting.</fp-empty
        >
      }
    </fp-list>
    @if (protecting(); as preview) {
      <fp-preview-access
        [name]="project().name"
        [preview]="preview === 'any' ? undefined : preview"
        (closed)="protecting.set(undefined)"
      />
    }
  `,
})
export class ProjectPreviews {
  private readonly server = inject(Server);
  private readonly confirm = inject(Confirm);
  readonly project = input.required<Wire['Project']>();
  readonly list = listing(['number', 'expires_at']);
  readonly previews = this.server.query(
    () => ['project', this.project().name, 'previews', this.list.query()],
    () =>
      this.server.api.get('/api/v1/projects/{p}/previews', {
        params: { path: { p: this.project().name }, query: this.list.query() },
      }),
  );
  // Overview warns about the preview default; these are about previews with their own setting.
  readonly warnings = computed(
    () => this.previews.data()?.items.flatMap((v) => (v.access?.source === 'preview' && v.access.warnings) || []) ?? [],
  );
  readonly sources: Record<string, string> = {
    preview: 'Set for this PR',
    project: 'Project default',
    server: 'Server default',
  };
  // The preview whose access is being edited: a number, or 'any' to enter one.
  readonly protecting = signal<number | 'any' | undefined>(undefined);
  async deletePreview(n: number) {
    const { name } = this.project();
    if (
      await this.confirm.ask(
        'Delete PR ' + n + ' preview of ' + name + '?',
        'The site, its own access setting and tokens restricted to it will be removed.',
        { danger: true },
      )
    )
      void this.server.write(
        this.server.api.delete('/api/v1/projects/{p}/previews/{n}', { params: { path: { p: name, n } } }),
        { changes: [['project', name], ['projects']], done: () => 'Deleted the preview of PR ' + n + '.' },
      );
  }
}
