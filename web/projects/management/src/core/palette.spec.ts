import { matches, searchTerm } from './palette';

describe('quick navigation', () => {
  it('matches typed words in any order', () => {
    expect(matches('Manage tokens · docs github.com/acme/docs', 'manage tokens docs')).toBe(true);
    expect(matches('Project · docs github.com/acme/docs', 'ACME')).toBe(true);
    expect(matches('Project · docs github.com/acme/docs', 'spa')).toBe(false);
    expect(matches('Projects', '')).toBe(true);
  });
  it.each([
    ['docs', 'docs'],
    ['Manage tokens', ''],
    ['manage tok', ''],
    ['manage tokens docs', 'docs'],
    ['Edit settings · docs', 'docs'],
    ['open repository docs', 'docs'],
    ['edit', 'edit'], // may well be a project
  ])('asks the server for %s as "%s"', (typed, term) => expect(searchTerm(typed)).toBe(term));
});
