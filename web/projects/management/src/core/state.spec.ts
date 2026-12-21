import { TestBed } from '@angular/core/testing';
import { provideHttpClient, withInterceptors } from '@angular/common/http';
import { provideHttpClientTesting, HttpTestingController } from '@angular/common/http/testing';
import { provideTanStackQuery, QueryClient } from '@tanstack/angular-query';
import { provideRouter } from '@angular/router';
import { firstValueFrom, throwError } from 'rxjs';
import { inviteFragment, management, State } from './state';
import { normalize } from './list';
import { passwordError, Access } from '../features/access';

describe('Management', () => {
  it('accepts invitation fragments only on login', () => {
    expect(inviteFragment(new URL('https://server/login#invite=abc-_2'))).toBe('abc-_2');
    expect(inviteFragment(new URL('https://server/login#invite=%00'))).toBeNull();
    expect(inviteFragment(new URL('https://server/projects#invite=secret'))).toBe('');
  });
  it('normalizes URL paging without passing unsupported sort keys', () => {
    expect(normalize({ page: '-1', q: ' test ', sort: 'bad', order: 'down' }, ['name'])).toEqual({
      page: 1,
      q: 'test',
      sort: undefined,
      order: undefined,
    });
    expect(normalize({ page: '3', sort: 'name', order: 'desc' }, ['name'])).toMatchObject({
      page: 3,
      sort: 'name',
      order: 'desc',
    });
  });
  it('checks both Unicode character and byte limits', () => {
    expect(passwordError('🌱'.repeat(7), '🌱'.repeat(7))).toBeTruthy();
    expect(passwordError('🌱'.repeat(64), '🌱'.repeat(64))).toBe('');
    expect(passwordError('🌱'.repeat(65), '🌱'.repeat(65))).toBeTruthy();
    expect(passwordError('abcdefgh', 'abcdefgx')).toMatch(/match/);
  });
  it('generates by default and clears manual password fields', () => {
    const fixture = TestBed.createComponent(Access);
    fixture.componentRef.setInput('label', 'Production');
    const editor = fixture.componentInstance;
    editor.model.update((m) => ({ ...m, mode: 'password' }));
    fixture.detectChanges();
    expect(editor.value()).toEqual({ mode: 'password', generate_password: true });
    editor.model.set({ mode: 'password', password: 'abcdefgh', repeat: 'abcdefgh', generate: false });
    fixture.detectChanges();
    expect(editor.value()).toEqual({ mode: 'password', password: 'abcdefgh' });
    editor.clear();
    fixture.detectChanges();
    expect(editor.value()).toBeUndefined();
    expect(fixture.nativeElement.querySelector('input[type=password]')).toBeNull();
  });
  it('keeps CSRF in memory, scopes the query and never retries a failed write', async () => {
    TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        provideHttpClient(withInterceptors([management])),
        provideHttpClientTesting(),
        provideTanStackQuery(() => new QueryClient()),
      ],
    });
    const s = TestBed.inject(State),
      http = TestBed.inject(HttpTestingController);
    const init = s.init();
    http.expectOne('/api/v1/auth/session').flush({ csrf_token: 'test-csrf', account: { id: 4, role: 'member' } });
    await init;
    TestBed.tick();
    const request = firstValueFrom(s.api.post('/api/v1/auth/logout'));
    const post = http.expectOne('/api/v1/auth/logout');
    expect(post.request.headers.get('X-Forge-Pages-CSRF')).toBe('test-csrf');
    post.flush(null);
    await request;
    let attempts = 0;
    const keys = s.cache
      .getQueryCache()
      .getAll()
      .map((q) => q.queryKey);
    expect(keys).toContainEqual([4, 'me']);
    expect(JSON.stringify(keys)).not.toContain('test-csrf');
    s.cache.clear();
    await s.write(
      throwError(() => {
        attempts++;
        return Error();
      }),
    );
    expect(attempts).toBe(1);
    expect(s.cache.getMutationCache().getAll()).toHaveLength(0);
  });
});
