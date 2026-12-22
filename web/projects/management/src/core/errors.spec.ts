import { HttpErrorResponse } from '@angular/common/http';
import { current, temporary } from './errors';

describe('Errors', () => {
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
  it.each([
    [undefined, 'loaded'],
    [503, 'loaded'],
    [404, undefined],
  ])('keeps loaded data unless the server refuses: %s', (status, expected) => {
    const error = () => status && new HttpErrorResponse({ status });
    expect(current({ data: () => 'loaded', error })).toBe(expected);
  });
});
