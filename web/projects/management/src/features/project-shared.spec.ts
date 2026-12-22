import { defaultNames, needsAttention } from './project-shared';

describe('project helpers', () => {
  // The same rules as server/internal/projects/naming.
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
