import { Component, computed, effect, inject, input } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { message } from './state';
import { Empty } from './ui';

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
@Component({
  selector: 'fp-list',
  imports: [HlmButton, HlmInput, Empty],
  template: `
    <div class="line filters">
      <input
        hlmInput
        type="search"
        aria-label="Search"
        placeholder="Search…"
        [value]="list().query().q ?? ''"
        (change)="list().change('q', $any($event.target).value)"
      />
      <select
        aria-label="Sort by"
        [value]="list().query().sort ?? ''"
        (change)="list().change('sort', $any($event.target).value)"
      >
        <option value="">Default sort</option>
        @for (s of list().sorts; track s) {
          <option [value]="s" [selected]="list().query().sort === s">{{ s.replaceAll('_', ' ') }}</option>
        }
      </select>
      <select
        aria-label="Order"
        [value]="list().query().order ?? ''"
        (change)="list().change('order', $any($event.target).value)"
      >
        <option value="">Default order</option>
        <option value="asc">Ascending</option>
        <option value="desc">Descending</option>
      </select>
      <ng-content select="[filters]" />
    </div>
    @if (error()) {
      <p role="alert">{{ message(error()) }}</p>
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
        <div class="line pager">
          <small
            >{{ 1 + (data.page - 1) * data.page_size }}–{{ min(data.page * data.page_size, data.total) }} of
            {{ data.total }}</small
          >
          @if (data.page > 1 || data.total > data.page_size) {
            <button hlmBtn variant="outline" [disabled]="data.page <= 1" (click)="list().change('page', data.page - 1)">
              Previous
            </button>
            <button
              hlmBtn
              variant="outline"
              [disabled]="data.page * data.page_size >= data.total"
              (click)="list().change('page', data.page + 1)"
            >
              Next
            </button>
          }
        </div>
      }
    } @else {
      <p role="status">Loading…</p>
    }
  `,
})
export class List {
  readonly page = input<Page>();
  readonly error = input<unknown>();
  readonly list = input.required<ReturnType<typeof listing>>();
  readonly min = Math.min;
  readonly message = message;
  constructor() {
    effect(() => {
      const page = this.page();
      if (page && page.page > 1 && (page.page - 1) * page.page_size >= page.total)
        this.list().change('page', Math.max(1, Math.ceil(page.total / page.page_size)), true);
    });
  }
}
