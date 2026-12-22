import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';

import { fakeApi, fakeLocation, provideFakes, settle, text } from '../testing/fakes';
import { routes } from './app.routes';

describe('routes', () => {
  it('shows forge-pages branding and a not-found page for unknown paths', async () => {
    TestBed.configureTestingModule({ providers: [provideRouter(routes), ...provideFakes(fakeApi(), fakeLocation())] });
    const harness = await RouterTestingHarness.create('/nope');
    await settle(harness.fixture);
    expect(text(harness.fixture)).toContain('forge-pages');
    expect(text(harness.fixture)).toContain('Page not found');
  });
});
