import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter, Router } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { exact, flag, listing, normalize, oneOf, text } from './list';

@Component({ template: '' })
class Folder {
  readonly list = listing(['name', 'size'], { type: text }, { path: exact });
}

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
  it('keeps the place of a list when its filters are cleared', async () => {
    TestBed.configureTestingModule({ providers: [provideRouter([{ path: '', component: Folder }])] });
    const harness = await RouterTestingHarness.create();
    const { list } = await harness.navigateByUrl('/?path=%20a&sort=size', Folder);
    expect(list.query()).toMatchObject({ path: ' a', sort: 'size', page: 1 });
    expect(list.filtered()).toBe(false);
    list.change('q', 'x');
    await harness.fixture.whenStable();
    expect(list.filtered()).toBe(true);
    list.clear();
    await harness.fixture.whenStable();
    expect(list.filtered()).toBe(false);
    expect(TestBed.inject(Router).url).toBe('/?path=%20a&sort=size');
  });
});
