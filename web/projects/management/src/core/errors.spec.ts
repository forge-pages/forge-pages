import { HttpErrorResponse } from '@angular/common/http';
import { temporary } from './errors';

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
});
