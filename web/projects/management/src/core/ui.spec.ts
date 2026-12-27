import { inputBinding, Type } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { ForgeLink, refLabel, runLabel } from './ui';

function render(component: Type<unknown>, inputs: Record<string, unknown>) {
  const fixture = TestBed.createComponent(component, {
    bindings: Object.entries(inputs).map(([name, value]) => inputBinding(name, () => value)),
  });
  fixture.detectChanges();
  return fixture.nativeElement as HTMLElement;
}

describe('forge links', () => {
  const commit = {
    forge: 'github.com',
    what: 'Commit',
    text: '9fceb02',
    url: 'https://github.com/acme/docs/commit/9f',
  };

  it('opens in a new tab and says what is where', () => {
    const link = render(ForgeLink, commit).querySelector('a')!;
    expect(link.getAttribute('href')).toBe(commit.url);
    expect(link.target).toBe('_blank');
    expect(link.rel).toBe('noopener noreferrer');
    expect(link.getAttribute('aria-label')).toBe('Commit 9fceb02 on github.com');
    expect(link.textContent?.trim()).toBe('9fceb02');
    expect(link.querySelector('ng-icon')?.getAttribute('aria-hidden')).toBe('true');
  });
  it('names the forge once', () => {
    const user = render(ForgeLink, { ...commit, what: 'User', text: 'github.com/alice' });
    expect(user.querySelector('a')?.getAttribute('aria-label')).toBe('User github.com/alice');
  });
  it('is plain text without a URL, and no button', () => {
    const text = render(ForgeLink, { ...commit, url: undefined, full: '9fceb02d0ae5' });
    expect(text.querySelector('a, [tabindex], ng-icon')).toBeNull();
    expect(text.textContent?.trim()).toBe('9fceb02');
    expect(render(ForgeLink, { ...commit, url: undefined, button: true }).textContent?.trim()).toBe('');
  });
  it('shows a button with its own accessible name', () => {
    const button = render(ForgeLink, { ...commit, button: true, text: 'Open', label: 'Open acme' }).querySelector('a')!;
    expect(button.dataset['slot']).toBe('button');
    expect(button.getAttribute('aria-label')).toBe('Open acme');
    expect(button.rel).toBe('noopener noreferrer');
  });
});

describe('labels', () => {
  it.each([
    ['refs/heads/feature/login', 'Branch', 'feature/login'],
    ['refs/tags/v1.2', 'Tag', 'v1.2'],
    ['refs/pull/42/merge', undefined, 'PR 42'],
    ['refs/merge-requests/7/head', undefined, 'PR 7'],
    ['refs/pull/x', 'Ref', 'refs/pull/x'],
    ['refs/pull/42bogus', 'Ref', 'refs/pull/42bogus'],
    ['refs/pull/42/anything', 'Ref', 'refs/pull/42/anything'],
    ['refs/merge-requests/7/head/x', 'Ref', 'refs/merge-requests/7/head/x'],
    ['main', 'Ref', 'main'],
    [undefined, 'Ref', ''],
  ])('names the ref %s', (ref, what, text) => expect(refLabel(ref)).toMatchObject({ text, ...(what && { what }) }));
  it.each([
    [{ run_number: '128', run_id: '9876' }, '#128'],
    [{ run_id: '9876' }, '#9876'],
    [{}, ''],
    [undefined, ''],
  ])('names the CI run %o', (ci, text) => expect(runLabel(ci)).toBe(text));
});
