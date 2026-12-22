import { flag, normalize, oneOf, text } from './list';

describe('List', () => {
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
});
