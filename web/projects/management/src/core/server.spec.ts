import { TestBed } from '@angular/core/testing';
import { provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideTanStackQuery, QueryClient } from '@tanstack/angular-query';
import { firstValueFrom, of, throwError } from 'rxjs';
import { Confirm } from './confirm';
import { Server } from './server';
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
