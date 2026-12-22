import { Component, computed, effect, inject, input } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideSearch } from '@ng-icons/lucide';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInputGroupImports } from '@spartan-ng/helm/input-group';
import { HlmPaginationImports } from '@spartan-ng/helm/pagination';
import { message } from './state';
import { Alert, Empty, Loading, Select, type Option } from './ui';

type Page = { page: number; page_size: number; total: number };
export function normalize<S extends string>(raw: Record<string, string>, sorts: readonly S[]) {
  const page = Number(raw['page']);
  const order = raw['order'] === 'desc' ? ('desc' as const) : raw['order'] === 'asc' ? ('asc' as const) : undefined;
  return {
    page: Number.isSafeInteger(page) && page > 0 ? page : 1,
    q: typeof raw['q'] === 'string' ? raw['q'].trim() || undefined : undefined,
    sort: sorts.find((s) => s === raw['sort']),
    order,
  };
}
export function listing<const S extends string>(...sorts: S[]) {
  const route = inject(ActivatedRoute),
    router = inject(Router);
  const params = toSignal(route.queryParams, { initialValue: route.snapshot.queryParams });
  const query = computed(() => normalize(params(), sorts));
  // Corrections replace the history entry so Back still leaves the list.
  function change(key: string, value: string | number, replaceUrl = false) {
    void router.navigate([], {
      relativeTo: route,
      replaceUrl,
      queryParamsHandling: 'merge',
      queryParams: { page: null, [key]: value || null },
    });
  }
  // Search and filters narrow a list; paging and ordering don't.
  const filtered = computed(() =>
    Object.entries(params()).some(([key, value]) => !['page', 'sort', 'order'].includes(key) && !!value),
  );
  function clear() {
    const { sort, order } = query();
    void router.navigate([], { relativeTo: route, queryParams: { sort, order } });
  }
  return { sorts, query, params, change, filtered, clear };
}
// Data table frame (SimUI data table): a toolbar with search, sort and the page's own filters, the projected
// table or empty state, then URL-driven pagination with the visible range.
@Component({
  selector: 'fp-list',
  imports: [HlmButton, HlmInputGroupImports, HlmPaginationImports, NgIcon, Empty, Select, Loading, Alert],
  providers: [provideIcons({ lucideSearch })],
  host: { class: 'grid gap-4' },
  template: `
    <div class="flex flex-wrap items-end gap-2">
      <div hlmInputGroup class="min-w-48 flex-[2_1_14rem]">
        <div hlmInputGroupAddon><ng-icon name="lucideSearch" aria-hidden="true" /></div>
        <input
          hlmInputGroupInput
          type="search"
          aria-label="Search"
          placeholder="Search…"
          [value]="list().query().q ?? ''"
          (change)="list().change('q', $any($event.target).value)"
        />
      </div>
      <fp-select
        hideLabel
        class="flex-[1_1_9rem]"
        label="Sort by"
        [options]="sorts()"
        [value]="list().query().sort ?? ''"
        (valueChange)="list().change('sort', $event)"
      />
      <fp-select
        hideLabel
        class="flex-[1_1_9rem]"
        label="Order"
        [options]="orders"
        [value]="list().query().order ?? ''"
        (valueChange)="list().change('order', $event)"
      />
      <ng-content select="[filters]" />
    </div>
    @if (error()) {
      <fp-alert tone="error" role="alert">{{ message(error()) }}</fp-alert>
    } @else if (page(); as data) {
      @if (!data.total && list().filtered()) {
        <fp-empty icon="lucideSearchX" title="No matches"
          >Nothing matches this search and these filters.
          <button actions hlmBtn variant="outline" (click)="list().clear()">Clear filters</button>
        </fp-empty>
      } @else {
        <ng-content />
      }
      @if (data.total > 0) {
        <div class="flex flex-wrap items-center justify-between gap-2">
          <p class="text-muted-foreground text-xs tabular-nums">
            {{ 1 + (data.page - 1) * data.page_size }}–{{ min(data.page * data.page_size, data.total) }} of
            {{ data.total }}
          </p>
          @if (data.page > 1 || data.total > data.page_size) {
            <nav hlmPagination aria-label="Pages" class="mx-0 w-auto">
              <ul hlmPaginationContent>
                @if (data.page > 1) {
                  <li hlmPaginationItem>
                    <hlm-pagination-previous
                      [link]="[]"
                      [queryParams]="{ page: data.page > 2 ? data.page - 1 : null }"
                      queryParamsHandling="merge"
                    />
                  </li>
                }
                <li hlmPaginationItem>
                  <span class="text-muted-foreground px-2 text-xs tabular-nums"
                    >Page {{ data.page }} of {{ pages(data) }}</span
                  >
                </li>
                @if (data.page * data.page_size < data.total) {
                  <li hlmPaginationItem>
                    <hlm-pagination-next
                      [link]="[]"
                      [queryParams]="{ page: data.page + 1 }"
                      queryParamsHandling="merge"
                    />
                  </li>
                }
              </ul>
            </nav>
          }
        </div>
      }
    } @else {
      <fp-loading />
    }
  `,
})
export class List {
  readonly page = input<Page>();
  readonly error = input<unknown>();
  readonly list = input.required<ReturnType<typeof listing>>();
  readonly sorts = computed<Option[]>(() => [
    { value: '', label: 'Default sort' },
    ...this.list().sorts.map((s) => ({ value: s, label: 'Sort by ' + s.replaceAll('_', ' ') })),
  ]);
  readonly orders: Option[] = [
    { value: '', label: 'Default order' },
    { value: 'asc', label: 'Ascending' },
    { value: 'desc', label: 'Descending' },
  ];
  readonly min = Math.min;
  readonly message = message;
  pages(data: Page) {
    return Math.max(1, Math.ceil(data.total / data.page_size));
  }
  constructor() {
    effect(() => {
      const page = this.page();
      if (page && page.page > 1 && (page.page - 1) * page.page_size >= page.total)
        this.list().change('page', Math.max(1, Math.ceil(page.total / page.page_size)), true);
    });
  }
}
