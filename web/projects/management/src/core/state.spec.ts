import { TestBed } from '@angular/core/testing';
import { HttpErrorResponse, provideHttpClient, withInterceptors } from '@angular/common/http';
import { provideHttpClientTesting, HttpTestingController } from '@angular/common/http/testing';
import { provideTanStackQuery, QueryClient } from '@tanstack/angular-query';
import { provideRouter } from '@angular/router';
import { firstValueFrom, of, throwError } from 'rxjs';
import { inviteFragment, management, State } from './state';
import { normalize } from './list';
import { passwordError, Access } from '../features/access';
import { breadcrumbs } from './app';
import { Component, signal } from '@angular/core';
import { form, FormField, required } from '@angular/forms/signals';
import { applyServerErrors, fieldId, Fields } from './forms';

@Component({
  imports: [FormField, Fields],
  template: `<input [formField]="fields.name" [fpInvalid]="fields.name" [fpInvalidId]="id" /><fp-error
      [field]="fields.name"
      [id]="id"
    /><input [formField]="fields.other" />`,
})
class Named {
  readonly model = signal({ name: 'taken', other: '' });
  readonly fields = form(this.model, (p) => required(p.name, { message: 'Enter a name.' }));
  readonly id = fieldId('name');
}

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
    editor.clearSecrets();
    expect(editor.model()).toEqual({ mode: 'password', generate: false, password: '', repeat: '' });
    expect(editor.error()).toBeTruthy();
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
  it('names fixed sections and links only ancestors that are pages', () => {
    expect(breadcrumbs('/projects/settings/deployments/7')).toEqual([
      { label: 'Projects', url: '/projects' },
      { label: 'settings', url: '/projects/settings' },
      { label: 'Deployments', url: '/projects/settings/deployments' },
      { label: '7', url: null },
    ]);
    expect(breadcrumbs('/projects/register/new').map((c) => c.url)).toEqual(['/projects', null, null]);
    expect(breadcrumbs('/namespaces/fakeforge/tls/sub%20group')).toEqual([
      { label: 'Namespaces', url: '/namespaces' },
      { label: 'fakeforge', url: null },
      { label: 'tls', url: '/namespaces/fakeforge/tls' },
      { label: 'sub group', url: null },
    ]);
    expect(breadcrumbs('/admin/tls').map((c) => [c.label, c.url])).toEqual([
      ['Administration', null],
      ['TLS', null],
    ]);
  });
  it('returns focus to the opener after a confirmed write, or to the main region when it is gone', async () => {
    TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        provideHttpClient(),
        provideHttpClientTesting(),
        provideTanStackQuery(() => new QueryClient()),
      ],
    });
    const s = TestBed.inject(State);
    vi.spyOn(s.cache, 'invalidateQueries').mockResolvedValue();
    const opener = document.body.appendChild(document.createElement('button'));
    const main = document.body.appendChild(
      Object.assign(document.createElement('main'), { id: 'content', tabIndex: -1 }),
    );
    opener.focus();
    const answer = s.confirm('Revoke?', '');
    opener.blur();
    s.answer(true);
    expect(await answer).toBe(true);
    await s.write(of(null));
    TestBed.tick();
    expect(document.activeElement).toBe(opener);
    opener.focus();
    void s.confirm('Delete?', '');
    s.answer(true);
    opener.remove();
    await s.write(of(null));
    TestBed.tick();
    expect(document.activeElement).toBe(main);
    main.remove();
  });
  it('shows server validation errors at the field until it changes', async () => {
    const fixture = TestBed.createComponent(Named);
    const { fields } = fixture.componentInstance;
    await fixture.whenStable();
    const [input] = fixture.nativeElement.querySelectorAll('input') as HTMLInputElement[];
    const conflict = (code: string) =>
      new HttpErrorResponse({ status: 409, error: { error: { code, message: 'Name taken.', hint: 'Pick another.' } } });
    expect(applyServerErrors(conflict('project_exists'), { name_taken: fields.name })).toBe(false);
    expect(applyServerErrors(Error('offline'), { name_taken: fields.name })).toBe(false);
    expect(applyServerErrors(conflict('name_taken'), { name_taken: fields.name })).toBe(true);
    await fixture.whenStable();
    expect(input.getAttribute('aria-invalid')).toBe('true');
    const error = fixture.nativeElement.querySelector('#' + input.getAttribute('aria-describedby'));
    expect(error?.textContent.trim()).toBe('Name taken. Pick another.');
    fields.name().value.set('free');
    await fixture.whenStable();
    expect(input.hasAttribute('aria-invalid')).toBe(false);
    expect(input.hasAttribute('aria-describedby')).toBe(false);
    // Submitting marked the field touched, so client validators now show at once.
    fields.name().value.set('');
    await fixture.whenStable();
    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(fixture.nativeElement.querySelector('[data-slot=field-error]').textContent.trim()).toBe('Enter a name.');
  });
});
