import { computed, inject, Injectable, signal } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { hashKey, injectQuery, QueryClient } from '@tanstack/angular-query';
import { Observable, firstValueFrom } from 'rxjs';
import { injectApi } from '@shared/api/client';
import { message, temporary } from './errors';
import { Focus } from './focus';
import { Notices } from './notices';
import { Secrets } from './secrets';
import { Session } from './session';

// What queries read. A key continues with what identifies one resource and what is read of it, so that its start
// names everything below it: ['project', name] also covers ['project', name, 'tokens', params].
export type Resource =
  'me' | 'projects' | 'project' | 'namespaces' | 'namespace' | 'repositories' | 'accounts' | 'invites' | 'certificates';
export type Key = readonly [Resource, ...unknown[]];

// What enabling, joining, leaving or disabling a namespace changes. Accounts list their personal ones.
export const namespaceChanges: Key[] = [
  ['namespaces'],
  ['namespace'],
  ['projects'],
  ['project'],
  ['repositories'],
  ['accounts'],
];

// One thing the server can be asked for.
export type Read<T> = {
  key: Key;
  request: () => Observable<T>;
  // The start of the keys of the lists that have a row for it. A refusal means that they are out of date.
  lists?: Key;
};

export type Write<T> = {
  // The start of the keys whose data the request changes. They are read again, also after a failure: the request
  // may have worked, or have been refused because the page was out of date.
  changes: Key[];
  // Says what happened instead of "Saved."; false says nothing.
  done?: (data: T) => string | false | void;
  // Attaches a validation error to form fields (forms.ts) and reports whether it did.
  toFields?: (e: unknown) => boolean;
};

// Whether two query keys read the same list with different parameters (the trailing object).
function sameList(a: readonly unknown[], b: readonly unknown[]) {
  const params = (key: readonly unknown[]) => typeof key.at(-1) === 'object';
  return params(a) && params(b) && hashKey(a.slice(0, -1)) === hashKey(b.slice(0, -1));
}

// Reads from and writes to the management API. Every query belongs to the signed-in account.
@Injectable({ providedIn: 'root' })
export class Server {
  readonly api = injectApi();
  private readonly cache = inject(QueryClient);
  private readonly session = inject(Session);
  private readonly notices = inject(Notices);
  private readonly focus = inject(Focus);
  private readonly secrets = inject(Secrets);
  readonly pending = signal(false);
  readonly info = injectQuery(() => ({
    queryKey: ['server'],
    queryFn: () => firstValueFrom(this.api.get('/api/v1/server')),
  }));
  readonly forges = injectQuery(() => ({
    queryKey: ['forges'],
    queryFn: () => firstValueFrom(this.api.get('/api/v1/forges')),
  }));
  readonly loginForges = computed(() => this.forges.data()?.filter((f) => f.login) ?? []);
  readonly url = computed(() => this.info.data()?.public_url ?? location.origin);
  readonly loginCommand = computed(() => 'git pages login --server ' + this.url());
  readonly me = this.query(['me'], () => this.api.get('/api/v1/me'));
  query<T>(resource: Key | (() => Key), request: () => Observable<T>, enabled = () => true, poll?: (v: T) => boolean) {
    return this.read(() => ({ key: typeof resource === 'function' ? resource() : resource, request }), {
      enabled,
      poll,
    });
  }
  // Like query, for something that prefetch reads too. `seed` is what to show until the first answer arrives, such as
  // the row of a list (row).
  read<T>(
    read: () => Read<T>,
    { enabled, poll, seed }: { enabled?: () => boolean; poll?: (v: T) => boolean; seed?: () => T | undefined } = {},
  ) {
    return injectQuery(() => {
      const { key, ...rest } = read();
      const account = this.session.account()?.id;
      const queryKey = [account, ...key];
      return {
        queryKey,
        enabled: !!account && (enabled?.() ?? true),
        queryFn: () => this.ask(account, rest),
        // Searching, sorting and paging keep the rows on screen until the new ones arrive.
        placeholderData: (previous: unknown, query?: { queryKey: readonly unknown[] }) =>
          (query && sameList(query.queryKey, queryKey) ? previous : seed?.()) as never,
        refetchInterval: (q: { state: { data?: T } }) => (q.state.data && poll?.(q.state.data) ? 15000 : false),
      };
    });
  }
  // Reads what is likely to be on screen next, unless it was read moments ago. The page that shows it checks as usual
  // whether it is current, and reports a failure.
  prefetch(...reads: Read<unknown>[]) {
    const account = this.session.account()?.id;
    for (const { key, ...rest } of reads)
      void this.cache.prefetchQuery({
        queryKey: [account, ...key],
        queryFn: () => this.ask(account, rest),
        staleTime: 10_000,
      });
  }
  private async ask<T>(account: number | undefined, { request, lists }: Omit<Read<T>, 'key'>) {
    try {
      return await firstValueFrom(request());
    } catch (e) {
      // What the server refuses must not come back from a list's row (row) while it is asked again.
      if (lists && !temporary(e)) void this.outdated(account, lists);
      throw e;
    }
  }
  // Has everything whose key starts with `key` read again.
  private async outdated(account: number | undefined, key: Key) {
    const affected = { queryKey: [account, ...key] };
    // An answer still on its way may be from before the change, and would pass for a current one.
    await this.cache.cancelQueries(affected);
    await this.cache.invalidateQueries(affected);
  }
  // The newest row that matches in the lists read so far whose keys start with `lists`. A list that failed
  // to refresh is invalidated too.
  row<T>(lists: Key, matches: (row: T) => boolean): T | undefined {
    return this.cache
      .getQueryCache()
      .findAll({ queryKey: [this.session.account()?.id, ...lists] })
      .filter((list) => !list.state.isInvalidated)
      .sort((a, b) => b.state.dataUpdatedAt - a.state.dataUpdatedAt)
      .flatMap((list) => (list.state.data as { items?: T[] } | undefined)?.items ?? [])
      .find(matches);
  }
  // Reads everything on screen again.
  refresh() {
    return this.cache.invalidateQueries();
  }
  // Secret-bearing requests bypass the mutation cache entirely, including mutation variables.
  async write<T>(request: Observable<T>, { changes, done, toFields }: Write<T>) {
    if (this.pending()) return;
    const opener = this.focus.current();
    const csrf = this.session.csrf();
    const account = this.session.account()?.id;
    let invalidField = false;
    this.pending.set(true);
    this.notices.clear();
    try {
      const data = await firstValueFrom(request);
      if (this.session.csrf() !== csrf) return;
      const text = done?.(data) ?? 'Saved.';
      if (text) this.notices.succeed(text);
    } catch (e) {
      if (e instanceof HttpErrorResponse && e.status === 403) await this.session.refresh();
      if (toFields?.(e)) {
        this.notices.fail('Check the highlighted field.');
        invalidField = true;
        return;
      }
      this.notices.fail(
        message(e) +
          (e instanceof HttpErrorResponse && e.status > 0 && e.status < 500
            ? ''
            : ' Check the result before retrying. Rotate any lost password or replace and revoke a lost credential.'),
      );
    } finally {
      await Promise.all(changes.map((key) => this.outdated(account, key)));
      this.pending.set(false);
      // The credentials dialog restores focus itself when it closes.
      if (this.secrets.shown().length) this.focus.remember(opener);
      else if (invalidField) this.focus.toInvalid();
      else this.focus.restore(opener);
    }
  }
}
