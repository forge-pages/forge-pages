import { Component, computed, effect, inject, input } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmInput } from '@spartan-ng/helm/input';
import { message } from './state';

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
  return { sorts, query, params, change };
}
@Component({
  selector: 'fp-list',
  imports: [HlmButton, HlmInput],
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
      <ng-content />
      <div class="line pager">
        <small
          >{{ data.total ? 1 + (data.page - 1) * data.page_size : 0 }}–{{
            min(data.page * data.page_size, data.total)
          }}
          of {{ data.total }}</small
        >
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
      </div>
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
