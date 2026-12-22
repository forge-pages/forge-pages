import { provideTanStackQuery, QueryClient } from '@tanstack/angular-query';
import { EnvironmentProviders, Provider } from '@angular/core';
import { ComponentFixture } from '@angular/core/testing';
import { vi } from 'vitest';

import { BrowserLocation } from '../app/viewer/browser-location';
import { ViewerApi, ViewerApiError } from '../app/viewer/viewer-api';
import type { ViewerErrorCode } from '../app/viewer/viewer-types';

/** A ViewerApi whose methods are mocks; tests stub the answers they need. */
export function fakeApi() {
  return {
    session: vi.fn().mockResolvedValue({ csrf_token: 'csrf', identities: [] }),
    transaction: vi.fn(),
    complete: vi.fn(),
    password: vi.fn(),
    startOAuth: vi.fn(),
    logoutInfo: vi.fn(),
    logout: vi.fn(),
  };
}

export function fakeLocation() {
  return { replace: vi.fn(), assign: vi.fn() };
}

export function provideFakes(
  api: ReturnType<typeof fakeApi>,
  location: ReturnType<typeof fakeLocation>,
): (Provider | EnvironmentProviders)[] {
  return [
    provideTanStackQuery(() => new QueryClient()),
    { provide: ViewerApi, useValue: api },
    { provide: BrowserLocation, useValue: location },
  ];
}

export function apiError(status: number, code: ViewerErrorCode, retryAfter?: number): ViewerApiError {
  return new ViewerApiError(status, code, code, retryAfter);
}

/** Lets pending promises and the resulting change detection run. */
export async function settle(fixture: ComponentFixture<unknown>): Promise<void> {
  for (let i = 0; i < 5; i++) {
    await new Promise((resolve) => setTimeout(resolve));
    await fixture.whenStable();
  }
}

export function text(fixture: ComponentFixture<unknown>): string {
  return (fixture.nativeElement as HTMLElement).textContent?.replace(/\s+/g, ' ').trim() ?? '';
}

export function button(fixture: ComponentFixture<unknown>, label: string): HTMLButtonElement {
  const found = [...(fixture.nativeElement as HTMLElement).querySelectorAll('button')].find((b) =>
    b.textContent?.includes(label),
  );
  if (!found) {
    throw new Error(`no button "${label}" in: ${text(fixture)}`);
  }
  return found;
}
