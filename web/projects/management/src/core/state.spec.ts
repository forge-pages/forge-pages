import { TestBed } from '@angular/core/testing';
import { HttpErrorResponse, provideHttpClient, withInterceptors } from '@angular/common/http';
import { provideHttpClientTesting, HttpTestingController } from '@angular/common/http/testing';
import { provideTanStackQuery, QueryClient } from '@tanstack/angular-query';
import { provideRouter } from '@angular/router';
import { firstValueFrom, of, throwError } from 'rxjs';
import { inviteFragment, loginError, management, State, temporary } from './state';
import { flag, normalize, oneOf, text } from './list';
import { Access, consequences, passwordLengthError } from '../features/access';
import { breadcrumbs } from './app';
import { Component, signal } from '@angular/core';
import { form, FormField, required } from '@angular/forms/signals';
import { applyServerErrors, branchName, fieldId, Fields } from './forms';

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
  it('accepts invite fragments only on login', () => {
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
    expect(normalize({ page_size: '50' }, []).page_size).toBe(50);
    expect(normalize({ page_size: '1000' }, []).page_size).toBeUndefined();
  });
  it('reads only supported filters from the URL', () => {
    const filters = { forge: text, access: oneOf('public', 'private'), eligible: flag };
    expect(normalize({ forge: ' github.com ', access: 'nonsense', eligible: 'yes', other: 'x' }, [], filters)).toEqual({
      page: 1,
      forge: 'github.com',
    });
    expect(normalize({ access: 'private', eligible: 'true' }, [], filters)).toMatchObject({
      access: 'private',
      eligible: true,
    });
  });
  it('rejects a branch of only spaces', () => {
    TestBed.runInInjectionContext(() => {
      const model = signal({ branch: '  ' });
      const fields = form(model, (p) => branchName(p.branch));
      expect(fields().invalid()).toBe(true);
      model.set({ branch: 'main' });
      expect(fields().invalid()).toBe(false);
    });
  });
  it('checks both Unicode character and byte limits', () => {
    expect(passwordLengthError('🌱'.repeat(7))).toBeTruthy();
    expect(passwordLengthError('🌱'.repeat(64))).toBe('');
    expect(passwordLengthError('🌱'.repeat(65))).toBeTruthy();
  });
  it('generates by default and clears manual password fields', () => {
    const fixture = TestBed.createComponent(Access);
    fixture.componentRef.setInput('label', 'Production');
    const editor = fixture.componentInstance;
    editor.model.update((m) => ({ ...m, mode: 'password' }));
    fixture.detectChanges();
    expect(editor.value()).toEqual({ mode: 'password', generate_password: true });
    const manual = { mode: 'password', rotate: false, generate: false } as const;
    editor.model.set({ ...manual, password: 'abcdefgh', repeat: 'abcdefgx' });
    expect(editor.error()).toMatch(/match/);
    editor.model.set({ ...manual, password: 'abcdefgh', repeat: 'abcdefgh' });
    fixture.detectChanges();
    expect(editor.value()).toEqual({ mode: 'password', password: 'abcdefgh' });
    editor.clearSecrets();
    expect(editor.model()).toEqual({ ...manual, password: '', repeat: '' });
    expect(editor.error()).toBeTruthy();
    editor.clear();
    fixture.detectChanges();
    expect(editor.value()).toBeUndefined();
    expect(fixture.nativeElement.querySelector('input[type=password]')).toBeNull();
  });
  it('sends only access changes and says what they do', () => {
    const fixture = TestBed.createComponent(Access);
    fixture.componentRef.setInput('label', 'Production');
    fixture.componentRef.setInput('current', { configured: 'password', effective: 'password', source: 'project' });
    fixture.detectChanges();
    const editor = fixture.componentInstance;
    expect(editor.value()).toBeUndefined();
    expect(consequences(editor)).toEqual([]);
    editor.model.update((m) => ({ ...m, rotate: true }));
    expect(editor.value()).toEqual({ mode: 'password', generate_password: true });
    expect(consequences(editor)).toEqual(['Production: the current password stops working.']);
    editor.model.update((m) => ({ ...m, mode: 'public' }));
    expect(editor.value()).toEqual({ mode: 'public' });
    expect(consequences(editor, { repoPrivate: true, overrides: 2 })).toEqual([
      'Production: password → public.',
      'The password no longer protects it.',
      'The repository is private: this publishes the built site to anyone.',
      '2 previews with their own access keep it.',
    ]);
    expect(consequences(editor, { repoPrivate: false }).join()).not.toContain('private');
  });
  it('keeps the invite when sign-in could not start', async () => {
    TestBed.configureTestingModule({
      providers: [
        provideRouter([]),
        provideHttpClient(),
        provideHttpClientTesting(),
        provideTanStackQuery(() => new QueryClient()),
      ],
    });
    const s = TestBed.inject(State);
    s.invite.set('abc');
    const login = s.login('github.com');
    const request = TestBed.inject(HttpTestingController).expectOne('/api/v1/auth/browser');
    expect(request.request.body.invite).toBe('abc');
    request.flush(null, { status: 503, statusText: 'Unavailable' });
    await login;
    expect(s.invite()).toBe('abc');
    expect(s.notice()?.tone).toBe('error');
  });
  it.each([
    ['identity_linked', /already linked to another account/],
    ['access_denied', /./],
    ['something_new', /./],
  ])('explains the sign-in error %s without showing the code', (code, sentence) => {
    expect(loginError(code)).toMatch(sentence);
    expect(loginError(code)).not.toContain(code);
  });
  it.each([
    [0, true],
    [502, true],
    [503, true],
    [401, false],
    [403, false],
    [404, false],
  ])('treats status %i as temporary: %s', (status, expected) => {
    expect(temporary(new HttpErrorResponse({ status }))).toBe(expected);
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
