import { inject } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { createOpenAPIHttpClient } from 'dfx-openapi';
import type { paths, components } from './schema';
export type Wire = components['schemas'];
export function injectApi() {
  return createOpenAPIHttpClient<paths>(inject(HttpClient), { baseUrl: '' });
}
