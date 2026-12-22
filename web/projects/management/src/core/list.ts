import {
  booleanAttribute,
  Component,
  computed,
  DestroyRef,
  effect,
  ElementRef,
  inject,
  input,
  output,
  viewChild,
} from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideArrowDown, lucideArrowUp, lucideChevronsUpDown, lucideSearch } from '@ng-icons/lucide';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInputGroupImports } from '@spartan-ng/helm/input-group';
import { HlmPaginationImports } from '@spartan-ng/helm/pagination';
import { message } from './state';
import { Alert, Empty, Loading } from './ui';

type Page = { page: number; page_size: number; total: number };
// Reads one filter from the URL; undefined when it is absent or not supported.
type Filter<T> = (raw: string) => T | undefined;
type Filters = Record<string, Filter<unknown>>;
type Values<F extends Filters> = { [K in keyof F]: ReturnType<F[K]> };

export const text: Filter<string> = (raw) => raw.trim() || undefined;
export const flag: Filter<true> = (raw) => (raw === 'true' ? true : undefined);
export function oneOf<const T extends string>(...values: T[]): Filter<T> {
  return (raw) => values.find((v) => v === raw);
}

export function normalize<S extends string, F extends Filters = Record<never, never>>(
  raw: Record<string, string>,
  sorts: readonly S[],
  filters = {} as F,
) {
  const page = Number(raw['page']);
  const order = raw['order'] === 'desc' ? ('desc' as const) : raw['order'] === 'asc' ? ('asc' as const) : undefined;
  const read = (key: string, filter: Filter<unknown>) => (typeof raw[key] === 'string' ? filter(raw[key]) : undefined);
  return {
    page: Number.isSafeInteger(page) && page > 0 ? page : 1,
    q: read('q', text) as string | undefined,
    sort: sorts.find((s) => s === raw['sort']),
    order,
    ...(Object.fromEntries(Object.entries(filters).map(([key, filter]) => [key, read(key, filter)])) as Values<F>),
  };
}

// A list whose page, search, sort and filters live in the URL. `query` is what the API gets.
export function listing<const S extends string, F extends Filters = Record<never, never>>(
  sorts: readonly S[],
  filters = {} as F,
) {
  const route = inject(ActivatedRoute),
    router = inject(Router);
  const params = toSignal(route.queryParams, { initialValue: route.snapshot.queryParams });
  const query = computed(() => normalize(params(), sorts, filters));
  // Corrections and typing replace the history entry, so Back still leaves the list.
  function update(queryParams: Record<string, string | number | null>, replaceUrl = false) {
    void router.navigate([], {
      relativeTo: route,
      replaceUrl,
      queryParamsHandling: 'merge',
      queryParams: { page: null, ...queryParams },
    });
  }
  // Search and filters narrow a list; paging and ordering don't.
  const filtered = computed(() => {
    const values: Record<string, unknown> = query();
    return ['q', ...Object.keys(filters)].some((key) => values[key] !== undefined);
  });
  return {
    query,
    filtered,
    change: (key: 'page' | 'q' | (keyof F & string), value: string | number, replaceUrl = false) =>
      update({ [key]: value || null }, replaceUrl),
    // Numbers and dates start with the highest or latest; a third click returns to the default order.
    toggleSort(key: string) {
      const { sort, order } = query();
      const first = /^(id|number)$|_at$/.test(key) ? 'desc' : 'asc';
      if (sort !== key) update({ sort: key, order: first });
      else if ((order ?? 'asc') === first) update({ sort: key, order: first === 'asc' ? 'desc' : 'asc' });
      else update({ sort: null, order: null });
    },
    clear() {
      const { sort, order } = query();
      void router.navigate([], { relativeTo: route, queryParams: { sort, order } });
    },
  };
}
export type Listing = Pick<ReturnType<typeof listing>, 'filtered' | 'toggleSort' | 'clear'> & {
  query: () => { q?: string; sort?: string; order?: 'asc' | 'desc' };
  change: (key: 'page' | 'q', value: string | number, replaceUrl?: boolean) => void;
};

// A sortable column header (SimUI data table): <th hlmTh fpSort="name" [list]="list">Project</th>.
@Component({
  selector: 'th[fpSort]',
  imports: [HlmButton, NgIcon],
  providers: [provideIcons({ lucideArrowUp, lucideArrowDown, lucideChevronsUpDown })],
  host: { scope: 'col', '[attr.aria-sort]': 'direction()' },
  template: `
    <button hlmBtn variant="ghost" size="sm" class="-mx-2 px-2" (click)="list().toggleSort(fpSort())">
      <ng-content />
      <ng-icon
        aria-hidden="true"
        [name]="
          direction() === 'ascending'
            ? 'lucideArrowUp'
            : direction() === 'descending'
              ? 'lucideArrowDown'
              : 'lucideChevronsUpDown'
        "
        [class.opacity-50]="!direction()"
      />
    </button>
  `,
})
export class Sort {
  readonly fpSort = input.required<string>();
  readonly list = input.required<Listing>();
  readonly direction = computed(() => {
    const { sort, order } = this.list().query();
    return sort !== this.fpSort() ? null : order === 'desc' ? 'descending' : 'ascending';
  });
}

// The visible range and previous/next. Pages live in the URL, or are emitted with `local`.
@Component({
  selector: 'fp-pager',
  imports: [HlmPaginationImports],
  host: { class: 'flex flex-wrap items-center justify-between gap-2 empty:hidden' },
  template: `
    @if (data(); as d) {
      <p class="text-muted-foreground text-xs tabular-nums">
        {{ 1 + (d.page - 1) * d.page_size }}–{{ min(d.page * d.page_size, d.total) }} of {{ d.total }}
      </p>
      @if (d.page > 1 || d.total > d.page_size) {
        <nav hlmPagination class="mx-0 w-auto" [attr.aria-label]="label()">
          <ul hlmPaginationContent>
            @if (d.page > 1) {
              <li hlmPaginationItem>
                @if (local()) {
                  <hlm-pagination-previous (click)="pick.emit(d.page - 1)" />
                } @else {
                  <hlm-pagination-previous
                    [link]="[]"
                    [queryParams]="{ page: d.page > 2 ? d.page - 1 : null }"
                    queryParamsHandling="merge"
                  />
                }
              </li>
            }
            @if (d.page * d.page_size < d.total) {
              <li hlmPaginationItem>
                @if (local()) {
                  <hlm-pagination-next (click)="pick.emit(d.page + 1)" />
                } @else {
                  <hlm-pagination-next [link]="[]" [queryParams]="{ page: d.page + 1 }" queryParamsHandling="merge" />
                }
              </li>
            }
          </ul>
        </nav>
      }
    }
  `,
})
export class Pager {
  readonly data = input<Page>();
  readonly label = input('Pages');
  readonly local = input(false, { transform: booleanAttribute });
  readonly pick = output<number>();
  readonly min = Math.min;
}

// Data table frame (SimUI data table): a toolbar with search, the page's own filters and its main action, the
// projected table or empty state, then pagination. With `compact`, short lists go without the search.
@Component({
  selector: 'fp-list',
  imports: [HlmButton, HlmInputGroupImports, NgIcon, Empty, Loading, Alert, Pager],
  providers: [provideIcons({ lucideSearch })],
  host: { class: 'grid min-w-0 gap-3' },
  template: `
    <div class="flex flex-wrap items-center gap-2 empty:hidden">
      @if (searchable()) {
        <div hlmInputGroup class="min-w-48 flex-[1_1_14rem] sm:max-w-xs">
          <div hlmInputGroupAddon><ng-icon name="lucideSearch" aria-hidden="true" /></div>
          <input
            #search
            hlmInputGroupInput
            type="search"
            aria-label="Search"
            [placeholder]="placeholder()"
            (input)="type(search.value)"
            (keydown.enter)="flush(search.value)"
          />
        </div>
        <ng-content select="[filters]" />
      }
      <ng-content select="[actions]" />
    </div>
    @if (error()) {
      <fp-alert tone="error">{{ message(error()) }}</fp-alert>
    } @else if (page(); as data) {
      @if (!data.total && list().filtered()) {
        <fp-empty icon="lucideSearchX" title="No matches"
          >Nothing matches this search and these filters.
          <button actions hlmBtn variant="outline" (click)="list().clear()">Clear filters</button>
        </fp-empty>
      } @else {
        <ng-content />
      }
      @if (data.total > (compact() ? data.page_size : 0)) {
        <fp-pager [data]="data" />
      }
    } @else {
      <fp-loading />
    }
  `,
})
export class List {
  readonly page = input<Page>();
  readonly error = input<unknown>();
  readonly list = input.required<Listing>();
  readonly placeholder = input('Search…');
  readonly compact = input(false, { transform: booleanAttribute });
  readonly search = viewChild<ElementRef<HTMLInputElement>>('search');
  readonly searchable = computed(() => {
    const page = this.page();
    return !this.compact() || this.list().filtered() || (!!page && page.total > page.page_size);
  });
  readonly message = message;
  private timer?: ReturnType<typeof setTimeout>;
  // Search follows typing after a short pause; Enter searches at once.
  type(value: string) {
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this.flush(value), 250);
  }
  flush(value: string) {
    clearTimeout(this.timer);
    if (value.trim() !== (this.list().query().q ?? '')) this.list().change('q', value.trim(), true);
  }
  constructor() {
    inject(DestroyRef).onDestroy(() => clearTimeout(this.timer));
    // The URL fills the field, except while someone is typing in it.
    effect(() => {
      const field = this.search()?.nativeElement,
        q = this.list().query().q ?? '';
      if (field && field !== document.activeElement) field.value = q;
    });
    effect(() => {
      const page = this.page();
      if (page && page.page > 1 && (page.page - 1) * page.page_size >= page.total)
        this.list().change('page', Math.max(1, Math.ceil(page.total / page.page_size)), true);
    });
  }
}
export const ListImports = [List, Sort] as const;
