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
import { NgTemplateOutlet } from '@angular/common';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { NgIcon } from '@ng-icons/core';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInputGroupImports } from '@spartan-ng/helm/input-group';
import { HlmPaginationImports, keepPaginationFocus } from '@spartan-ng/helm/pagination';
import { Select } from './select';
import { message, temporary } from './errors';
import { Alert, Empty, Loading } from './ui';

export type Paging = { page: number; page_size?: number };
type Page = Required<Paging> & { total: number };
const pageSizes = [10, 25, 50, 100];
// More rows than a page has by default. A larger page size must not hide the control that reduces it again.
const long = (page: Page) => page.total > Math.min(page.page_size, 25);
// Reads one filter from the URL; undefined when it is absent or not supported.
type Filter<T> = (raw: string) => T | undefined;
type Filters = Record<string, Filter<unknown>>;
type Values<F extends Filters> = { [K in keyof F]: ReturnType<F[K]> };

export const text: Filter<string> = (raw) => raw.trim() || undefined;
export const exact: Filter<string> = (raw) => raw || undefined;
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
    page_size: pageSizes.find((n) => String(n) === raw['page_size']),
    q: read('q', text) as string | undefined,
    sort: sorts.find((s) => s === raw['sort']),
    order,
    ...(Object.fromEntries(Object.entries(filters).map(([key, filter]) => [key, read(key, filter)])) as Values<F>),
  };
}

// A list whose page, page size, search, sort and filters live in the URL. `query` is what the API gets. `place` names
// parameters that say which list this is, such as a folder: they don't narrow it, and clearing the filters keeps them.
export function listing<
  const S extends string,
  F extends Filters = Record<never, never>,
  P extends Filters = Record<never, never>,
>(sorts: readonly S[], filters = {} as F, place = {} as P) {
  const route = inject(ActivatedRoute),
    router = inject(Router);
  const params = toSignal(route.queryParams, { initialValue: route.snapshot.queryParams });
  const query = computed(() => normalize(params(), sorts, { ...filters, ...place }));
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
    paginate: ({ page, page_size }: Paging) => update({ page: page > 1 ? page : null, page_size: page_size ?? null }),
    // Numbers, sizes and dates start with the highest or latest; a third click returns to the default order.
    toggleSort(key: string) {
      const { sort, order } = query();
      const first = /^(id|number|size)$|_at$/.test(key) ? 'desc' : 'asc';
      if (sort !== key) update({ sort: key, order: first });
      else if ((order ?? 'asc') === first) update({ sort: key, order: first === 'asc' ? 'desc' : 'asc' });
      else update({ sort: null, order: null });
    },
    clear() {
      const { sort, order, page_size, ...rest } = query();
      const kept = Object.fromEntries(Object.entries(rest).filter(([key]) => key in place));
      void router.navigate([], { relativeTo: route, queryParams: { ...kept, sort, order, page_size } });
    },
  };
}
export type Listing = Pick<ReturnType<typeof listing>, 'filtered' | 'paginate' | 'toggleSort' | 'clear'> & {
  query: () => { q?: string; sort?: string; order?: 'asc' | 'desc' };
  change: (key: 'page' | 'q', value: string | number, replaceUrl?: boolean) => void;
};

// A sortable column header (SimUI data table): <th hlmTh fpSort="name" [list]="list">Project</th>.
@Component({
  selector: 'th[fpSort]',
  imports: [HlmButton, NgIcon],
  host: { scope: 'col', '[attr.aria-sort]': 'direction()' },
  template: `
    <button hlmBtn variant="ghost" size="sm" class="-mx-2 px-2" (click)="list().toggleSort(fpSort())">
      <ng-content />
      @switch (direction()) {
        @case ('ascending') {
          <ng-icon name="lucideArrowUp" aria-hidden="true" />
        }
        @case ('descending') {
          <ng-icon name="lucideArrowDown" aria-hidden="true" />
        }
        @default {
          <ng-icon name="lucideChevronsUpDown" class="opacity-50" aria-hidden="true" />
        }
      }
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

// The visible range, the page size and links to the first, previous, nearby, next and last pages. Pages are
// links that live in the URL, or are emitted with `local`. With `compact`, short lists go without all of it.
// i(lucideChevronsLeft, lucideChevronLeft, lucideChevronRight, lucideChevronsRight)
@Component({
  selector: 'fp-pager',
  imports: [HlmPaginationImports, HlmButton, NgIcon, NgTemplateOutlet, Select],
  host: { class: '@container block empty:hidden' },
  template: `
    @if (shown(); as d) {
      <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div class="flex grow items-center justify-between gap-3 @lg:justify-start">
          <p class="text-muted-foreground text-xs tabular-nums">
            {{ 1 + (d.page - 1) * d.page_size }}–{{ min(d.page * d.page_size, d.total) }} of {{ d.total }}
          </p>
          @if (d.total > sizes[0]) {
            <fp-select
              class="w-32"
              label="Rows per page"
              hideLabel
              [options]="options"
              [value]="'' + d.page_size"
              (valueChange)="resize(+$event)"
            />
          }
        </div>
        @if (last() > 1) {
          <nav hlmPagination class="mx-0 w-auto @max-lg:grow" [aria-label]="label()">
            <ul hlmPaginationContent>
              <ng-container *ngTemplateOutlet="step; context: { to: 1, label: 'first', icon: 'lucideChevronsLeft' }" />
              <ng-container
                *ngTemplateOutlet="
                  step;
                  context: { to: max(1, d.page - 1), label: 'previous', icon: 'lucideChevronLeft' }
                "
              />
              @for (p of pages(); track p) {
                <li hlmPaginationItem [class]="near(p, d.page) ? '' : '@max-xs:hidden'">
                  @if (local()) {
                    <button
                      type="button"
                      hlmPaginationLink
                      class="tabular-nums"
                      [isActive]="p === d.page"
                      [attr.aria-label]="'Page ' + p"
                      (click)="pick.emit({ page: p, page_size: d.page_size })"
                    >
                      {{ p }}
                    </button>
                  } @else {
                    <a
                      hlmPaginationLink
                      class="tabular-nums"
                      [isActive]="p === d.page"
                      [attr.aria-label]="'Page ' + p"
                      [link]="[]"
                      [queryParams]="{ page: p > 1 ? p : null }"
                      queryParamsHandling="merge"
                      >{{ p }}</a
                    >
                  }
                </li>
              }
              <ng-container
                *ngTemplateOutlet="
                  step;
                  context: { to: min(last(), d.page + 1), label: 'next', icon: 'lucideChevronRight' }
                "
              />
              <ng-container
                *ngTemplateOutlet="step; context: { to: last(), label: 'last', icon: 'lucideChevronsRight' }"
              />
            </ul>
          </nav>
        }
      </div>
      <!-- At either end the arrows stay in place, disabled, so the others don't move under the pointer. -->
      <ng-template #step let-to="to" let-label="label" let-icon="icon">
        <li hlmPaginationItem>
          @if (to === d.page) {
            <button
              type="button"
              hlmBtn
              variant="ghost"
              size="icon"
              disabled
              [attr.aria-label]="'Go to ' + label + ' page'"
            >
              <ng-icon [name]="icon" aria-hidden="true" />
            </button>
          } @else if (local()) {
            <button
              type="button"
              hlmPaginationLink
              [attr.aria-label]="'Go to ' + label + ' page'"
              (click)="pick.emit({ page: to, page_size: d.page_size })"
            >
              <ng-icon [name]="icon" aria-hidden="true" />
            </button>
          } @else {
            <a
              hlmPaginationLink
              [attr.aria-label]="'Go to ' + label + ' page'"
              [link]="[]"
              [queryParams]="{ page: to > 1 ? to : null }"
              queryParamsHandling="merge"
            >
              <ng-icon [name]="icon" aria-hidden="true" />
            </a>
          }
        </li>
      </ng-template>
    }
  `,
})
export class Pager {
  readonly data = input<Page>();
  readonly label = input('Pages');
  readonly local = input(false, { transform: booleanAttribute });
  readonly compact = input(false, { transform: booleanAttribute });
  readonly pick = output<Paging>();
  readonly shown = computed(() => {
    const d = this.data();
    return d && (!this.compact() || long(d)) ? d : undefined;
  });
  readonly last = computed(() => {
    const d = this.data();
    return d ? Math.max(1, Math.ceil(d.total / d.page_size)) : 1;
  });
  // Up to five pages around the current one. The arrows lead to the first and last.
  readonly pages = computed(() => {
    const count = Math.min(5, this.last());
    const first = Math.max(1, Math.min((this.data()?.page ?? 1) - 2, this.last() - count + 1));
    return Array.from({ length: count }, (_, i) => first + i);
  });
  readonly sizes = pageSizes;
  readonly options = pageSizes.map((n) => ({ value: '' + n, label: n + ' per page' }));
  readonly min = Math.min;
  readonly max = Math.max;
  constructor() {
    keepPaginationFocus(this.pages);
    // Without a URL to correct (List does that), a page that no longer exists moves to the last one.
    effect(() => {
      const d = this.data();
      if (this.local() && d && d.page > this.last()) this.pick.emit({ page: this.last(), page_size: d.page_size });
    });
  }
  // The narrowest screens only have room for the pages next to the current one.
  near(page: number, current: number) {
    return Math.abs(page - current) < 2;
  }
  // Keeps the first visible row on screen.
  resize(page_size: number) {
    const d = this.data();
    if (d && page_size && page_size !== d.page_size)
      this.pick.emit({ page: Math.floor(((d.page - 1) * d.page_size) / page_size) + 1, page_size });
  }
}

// Data table frame (SimUI data table): a toolbar with search, the page's own filters and its main action, the
// projected table or empty state, then pagination. With `compact`, short lists go without the search.
// i(lucideSearchX)
@Component({
  selector: 'fp-list',
  imports: [HlmButton, HlmInputGroupImports, NgIcon, Empty, Loading, Alert, Pager],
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
            [attr.aria-label]="placeholder().replace('…', '')"
            [placeholder]="placeholder()"
            (input)="type(search.value)"
            (keydown.enter)="flush(search.value)"
          />
        </div>
        <ng-content select="[filters]" />
        @if (list().filtered() && shown()?.total) {
          <button hlmBtn variant="ghost" size="sm" (click)="clear()">Clear filters</button>
        }
      }
      <ng-content select="[actions]" />
    </div>
    @if (error()) {
      <fp-alert tone="error">{{ message(error()) }}</fp-alert>
    }
    @if (shown(); as data) {
      @if (!data.total && list().filtered()) {
        <fp-empty icon="lucideSearchX" title="No matches"
          >Nothing matches this search and these filters.
          <button actions hlmBtn variant="outline" (click)="clear()">Clear filters</button>
        </fp-empty>
      } @else {
        <ng-content />
      }
      @if (data.total) {
        <fp-pager [data]="data" [compact]="compact()" (pick)="list().paginate($event)" />
      }
    } @else if (!error()) {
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
    return !this.compact() || this.list().filtered() || (!!page && long(page));
  });
  readonly message = message;
  // Rows loaded before the server became unreachable stay; after a refusal they go.
  readonly shown = computed(() => (!this.error() || temporary(this.error()) ? this.page() : undefined));
  private timer?: ReturnType<typeof setTimeout>;
  // Search follows typing after a short pause; Enter searches at once.
  clear() {
    clearTimeout(this.timer);
    this.list().clear();
    const field = this.search()?.nativeElement;
    if (field) {
      field.value = '';
      field.focus();
    }
  }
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
