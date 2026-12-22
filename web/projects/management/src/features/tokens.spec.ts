import { lifetime } from './tokens';

describe('token lifetime', () => {
  it.each([
    ['2026-10-01T00:00:00Z', '90d'],
    ['2026-07-03T01:00:00Z', '1h'],
    ['2026-07-04T12:00:00Z', '36h'],
    ['2026-07-03T00:01:30Z', '90s'],
    ['2026-07-03T01:30:00Z', '90m'],
  ])('is exact until %s', (expires, text) => expect(lifetime('2026-07-03T00:00:00Z', expires)).toBe(text));
});
