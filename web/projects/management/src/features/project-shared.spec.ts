import { inputBinding } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { Wire } from '@shared/api/client';
import { DeployedBy, defaultNames, needsAttention } from './project-shared';

describe('project helpers', () => {
  // The same rules as libs/naming.
  it.each([
    ['github.com/acme/my.site', ['my-site', 'my-site-acme']],
    ['gitlab.com/Acme/Web_Team/Docs', ['docs', 'docs-web-team-acme']],
    ['github.com/acme/--', ['p', 'acme']],
    ['github.com/acme/' + 'x'.repeat(64), [undefined, undefined]],
    ['github.com/acme', []],
    ['', []],
  ])('names the project of %s', (repo, names) => expect(defaultNames(repo)).toEqual(names));
  it('points out domains that fail or stop renewing', () => {
    expect(needsAttention({ verified: true, tls: {} })).toBe(false);
    expect(needsAttention({ verified: false })).toBe(true);
    expect(needsAttention({ verified: true, tls: { last_error: 'failed' } })).toBe(true);
    expect(needsAttention({ verified: true, tls: { renewal_error: 'rate limited' } })).toBe(true);
  });
});

describe('who deployed', () => {
  beforeEach(() => TestBed.configureTestingModule({ providers: [provideRouter([])] }));
  function render(deployment: Partial<Wire['Deployment']>, manage_tokens = false) {
    const project = { name: 'docs', forge: 'github.com', capabilities: { manage_tokens } };
    const fixture = TestBed.createComponent(DeployedBy, {
      bindings: [
        inputBinding('project', () => project),
        inputBinding('deployment', () => ({ links: {}, created_by: 'oidc:repo:acme/docs', ...deployment })),
      ],
    });
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    return {
      text: element.textContent?.replace(/\s+/g, ' ').trim(),
      links: [...element.querySelectorAll('a')].map((a) => a.getAttribute('aria-label') ?? a.getAttribute('href')),
    };
  }

  it('names the actor and links the run', () => {
    const ci = { actor: 'dependabot[bot]', workflow: 'Pages', run_number: '128', run_id: '9876' };
    expect(render({ ci, links: { run: 'https://github.com/acme/docs/actions/runs/9876' } })).toEqual({
      text: 'by dependabot[bot] in Pages #128',
      links: ['CI run Pages #128 on github.com'],
    });
  });
  it('keeps the CI identity next to a run without an actor', () => {
    expect(render({ ci: { run_id: '9876' } }).text).toBe('by CI identity repo:acme/docs in #9876');
    expect(render({ ci: { workflow: 'Pages' } }).text).toBe('by CI identity repo:acme/docs in Pages');
  });
  it('falls back to the CI identity when no run was recorded', () => {
    const { text, links } = render({ created_by: 'oidc:repo:acme/docs:ref:refs/heads/main' });
    expect(text).toBe('by CI identity repo:acme/docs:ref:refs/heads/main');
    expect(links).toEqual([]);
  });
  it('links a project token only for those who manage tokens', () => {
    expect(render({ created_by: 'token:7' })).toEqual({ text: 'by Project token #7', links: [] });
    expect(render({ created_by: 'token:7' }, true).links).toEqual(['/projects/docs/tokens']);
  });
});
