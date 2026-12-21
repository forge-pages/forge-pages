import { provideHttpClient, withFetch, withNoXsrfProtection } from '@angular/common/http';
import { ApplicationConfig, provideBrowserGlobalErrorListeners } from '@angular/core';
import { provideRouter } from '@angular/router';
import { provideSpartanHlm } from '@spartan-ng/helm/utils';

import { routes } from './app.routes';

export const appConfig: ApplicationConfig = {
  providers: [
    provideBrowserGlobalErrorListeners(),
    provideRouter(routes),
    // Same-origin fetch; the viewer API uses its own CSRF header instead of Angular's cookie scheme.
    provideHttpClient(withFetch(), withNoXsrfProtection()),
    provideSpartanHlm(),
  ],
};
