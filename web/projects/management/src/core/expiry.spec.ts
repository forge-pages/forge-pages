import { durationMillis } from './expiry';

describe('expiry preview', () => {
  it.each([
    ['90d', 7776000000],
    ['1d2h30m', 95400000],
    ['1.5h', 5400000],
    ['90s', 90000],
    ['100ms', 100],
  ])('converts %s to milliseconds', (text, expected) => expect(durationMillis(text)).toBe(expected));
  it.each(['never', '0d', '-5m', '90', '1h30', '1d2d', '1000000d'])('omits a misleading date for %s', (text) =>
    expect(durationMillis(text)).toBeUndefined(),
  );
});
