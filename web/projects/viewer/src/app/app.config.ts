import { provideTheme } from 'dfx-theme';
import { provideTanStackQuery, QueryClient } from '@tanstack/angular-query';
import { provideHttpClient, withInterceptors, withNoXsrfProtection } from '@angular/common/http';
import { ApplicationConfig, provideBrowserGlobalErrorListeners } from '@angular/core';
import { provideRouter } from '@angular/router';
import { provideSpartanHlm } from '@spartan-ng/helm/utils';
import { provideIconFiles } from '@shared/icons/loader';

import { routes } from './app.routes';

export const appConfig: ApplicationConfig = {
  providers: [
    provideTheme(),
    provideTanStackQuery(() => new QueryClient()),
    provideBrowserGlobalErrorListeners(),
    provideRouter(routes),
    // Same-origin fetch; the viewer API uses its own CSRF header instead of Angular's cookie scheme.
    provideHttpClient(
      withInterceptors([(request, next) => next(request.clone({ credentials: 'same-origin', cache: 'no-store' }))]),
      withNoXsrfProtection(),
    ),
    provideSpartanHlm(),
    provideIconFiles(),
  ],
};
