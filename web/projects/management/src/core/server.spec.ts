import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { HttpErrorResponse, provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideTanStackQuery, QueryClient } from '@tanstack/angular-query';
import { firstValueFrom, Observable, of, Subject, throwError } from 'rxjs';
import { Confirm } from './confirm';
import { Read, Server } from './server';
import { management, Session } from './session';

describe('Server', () => {
  let server: Server;
  let cache: QueryClient;
  let http: HttpTestingController;

  beforeEach(async () => {
    TestBed.configureTestingModule({
      providers: [
        provideHttpClient(withInterceptors([management])),
        provideHttpClientTesting(),
        provideTanStackQuery(() => new QueryClient()),
      ],
    });
    server = TestBed.inject(Server);
    cache = TestBed.inject(QueryClient);
    http = TestBed.inject(HttpTestingController);
    const session = TestBed.inject(Session).refresh();
    http.expectOne('/api/v1/auth/session').flush({ csrf_token: 'test-csrf', account: { id: 4, role: 'member' } });
    await session;
    TestBed.tick();
  });

  it('keeps CSRF in memory, scopes the query and never retries a failed write', async () => {
    const request = firstValueFrom(server.api.post('/api/v1/auth/logout'));
    const post = http.expectOne('/api/v1/auth/logout');
    expect(post.request.headers.get('X-Forge-Pages-CSRF')).toBe('test-csrf');
    post.flush(null);
    await request;
    const keys = cache
      .getQueryCache()
      .getAll()
      .map((q) => q.queryKey);
    expect(keys).toContainEqual([4, 'me']);
    expect(JSON.stringify(keys)).not.toContain('test-csrf');
    let attempts = 0;
    await server.write(
      throwError(() => {
        attempts++;
        return Error();
      }),
      { changes: [] },
    );
    expect(attempts).toBe(1);
    expect(cache.getMutationCache().getAll()).toHaveLength(0);
  });
  it.each([
    ['worked', () => of(null)],
    ['failed', () => throwError(() => Error())],
  ])('reads only what a write changes again after it %s', async (_, request) => {
    const docs = [4, 'project', 'docs', 'tokens', { page: 1 }];
    const others = [
      [4, 'project', 'blog'],
      [4, 'projects', { page: 1 }],
      [5, 'project', 'docs'],
    ];
    for (const key of [docs, ...others]) cache.setQueryData(key, {});
    await server.write(request(), { changes: [['project', 'docs']] });
    expect(cache.getQueryState(docs)?.isInvalidated).toBe(true);
    for (const key of others) expect(cache.getQueryState(key)?.isInvalidated).toBe(false);
  });
  it('shows a row of a list until the detail arrives', async () => {
    const lists = (time: number, name: string, extra = {}) =>
      cache.setQueryData(
        [4, 'projects', { page: time }],
        { items: [{ name, page: time, ...extra }] },
        { updatedAt: time },
      );
    lists(1, 'docs');
    lists(3, 'docs');
    lists(2, 'docs');
    cache.setQueryData([5, 'projects', { page: 9 }], { items: [{ name: 'docs', page: 9 }] });
    type Row = { name: string; page?: number };
    const row = (name: string) => server.row<Row>(['projects'], (p) => p.name === name);
    expect(row('docs')?.page).toBe(3);
    expect(row('blog')).toBeUndefined();

    const answer = new Subject<Row>();
    const name = signal('docs');
    const project = TestBed.runInInjectionContext(() =>
      server.read<Row>(() => ({ key: ['project', name()], request: () => answer }), { seed: () => row(name()) }),
    );
    TestBed.tick();
    expect(project.data()).toEqual({ name: 'docs', page: 3 });
    answer.next({ name: 'docs' });
    answer.complete();
    await vi.waitFor(() => expect(project.data()).toEqual({ name: 'docs' }));
    // Another project must not show this one's data.
    name.set('blog');
    TestBed.tick();
    expect(project.data()).toBeUndefined();

    // What a write may have changed is not shown any more.
    await server.write(of(null), { changes: [['projects']] });
    expect(row('docs')).toBeUndefined();
  });
  it('reads ahead once, for the page that asks next', async () => {
    let requests = 0;
    const read: Read<number> = { key: ['project', 'docs'], request: () => of(++requests) };
    server.prefetch(read);
    server.prefetch(read);
    await vi.waitFor(() => expect(cache.getQueryData([4, 'project', 'docs'])).toBe(1));
    server.prefetch(read);
    expect(requests).toBe(1);
    const page = TestBed.runInInjectionContext(() => server.read(() => read));
    TestBed.tick();
    expect(page.data()).toBe(1);
    await vi.waitFor(() => expect(page.data()).toBe(2)); // read again as usual
  });
  it('does not show a row of a list again after the server refused the detail', async () => {
    cache.setQueryData([4, 'projects', { page: 1 }], { items: [{ name: 'docs' }] });
    type Row = { name: string };
    const row = () => server.row<Row>(['projects'], (p) => p.name === 'docs');
    let request = (): Observable<Row> => throwError(() => new HttpErrorResponse({ status: 503 }));
    const read = { key: ['project', 'docs'], lists: ['projects'], request: () => request() } satisfies Read<Row>;
    const refused = async () => {
      server.prefetch(read);
      await vi.waitFor(() => expect(cache.getQueryState([4, 'project', 'docs'])?.status).toBe('error'));
      cache.removeQueries({ queryKey: [4, 'project', 'docs'] }); // as after a while without use
    };
    await refused();
    expect(row()).toEqual({ name: 'docs' }); // the server couldn't say
    request = () => throwError(() => new HttpErrorResponse({ status: 403 }));
    await refused();
    request = () => new Subject<Row>();
    const project = TestBed.runInInjectionContext(() => server.read<Row>(() => read, { seed: row }));
    TestBed.tick();
    expect(project.isFetching()).toBe(true);
    expect(project.data()).toBeUndefined();

    // Nor from a list that is refused itself.
    cache.setQueryData([4, 'projects', { page: 1 }], { items: [{ name: 'docs' }] });
    expect(row()).toEqual({ name: 'docs' });
    await cache.prefetchQuery({
      queryKey: [4, 'projects', { page: 1 }],
      queryFn: () => Promise.reject(new HttpErrorResponse({ status: 403 })),
    });
    expect(row()).toBeUndefined();
  });
  it('does not keep what was asked before a write and answered after it', async () => {
    const before = new Subject<string>();
    let request = (): Observable<string> => before;
    const read: Read<string> = { key: ['project', 'docs', 'previews'], request: () => request() };
    server.prefetch(read);
    await vi.waitFor(() => expect(before.observed).toBe(true));
    await server.write(of(null), { changes: [['project', 'docs']] });
    before.next('before');
    before.complete();
    await new Promise((resolve) => setTimeout(resolve));
    expect(cache.getQueryData([4, 'project', 'docs', 'previews'])).toBeUndefined();
    request = () => of('after');
    const previews = TestBed.runInInjectionContext(() => server.read(() => read));
    TestBed.tick();
    await vi.waitFor(() => expect(previews.data()).toBe('after'));
  });
  it('returns focus to the opener after a confirmed write, or to the main region when it is gone', async () => {
    const confirm = TestBed.inject(Confirm);
    const opener = document.body.appendChild(document.createElement('button'));
    const main = document.body.appendChild(
      Object.assign(document.createElement('main'), { id: 'content', tabIndex: -1 }),
    );
    opener.focus();
    const answer = confirm.ask('Revoke', 'Revoke?', '');
    opener.blur();
    confirm.answer(true);
    expect(await answer).toBe(true);
    await server.write(of(null), { changes: [] });
    TestBed.tick();
    expect(document.activeElement).toBe(opener);
    opener.focus();
    void confirm.ask('Delete', 'Delete?', '');
    confirm.answer(true);
    opener.remove();
    await server.write(of(null), { changes: [] });
    TestBed.tick();
    expect(document.activeElement).toBe(main);
    main.remove();
  });
});
