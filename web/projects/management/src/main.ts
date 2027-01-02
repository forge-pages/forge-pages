import { inject, provideAppInitializer } from '@angular/core';
import { DATE_PIPE_DEFAULT_OPTIONS } from '@angular/common';
import { bootstrapApplication } from '@angular/platform-browser';
import { provideHttpClient, withInterceptors, withNoXsrfProtection } from '@angular/common/http';
import { PreloadAllModules, provideRouter, Router, Routes, withPreloading } from '@angular/router';
import { provideTanStackQuery, QueryClient } from '@tanstack/angular-query';
import { provideTheme, withThemeStorage } from 'dfx-theme';
import { provideSpartanHlm } from '@spartan-ng/helm/utils';
import { provideHlmSidebarConfig } from '@spartan-ng/helm/sidebar';
import { provideIconFiles } from '@shared/icons/loader';
import { App } from './core/app';
import { Auth } from './core/auth';
import { Login } from './core/login';
import { AboutPage, HelpPage, NotFound } from './core/pages';
import { management, Session } from './core/session';

const features = {
  projects: () => import('./features/projects').then((m) => m.routes),
  namespaces: () => import('./features/namespaces').then((m) => m.routes),
  account: () => import('./features/account').then((m) => m.routes),
  admin: () => import('./features/admin').then((m) => m.routes),
};
// The router loads the page's code after the session. Start now, so that it arrives meanwhile; the router reports
// a failure.
const first = location.pathname.split('/')[1] || 'projects';
if (Object.hasOwn(features, first)) features[first as keyof typeof features]().catch(() => undefined);

const routes: Routes = [
  { path: '', pathMatch: 'full', redirectTo: () => (inject(Session).account() ? '/projects' : '/login') },
  {
    path: 'login',
    component: Login,
    // Linking an identity comes back here too when it fails; its error belongs to Identities.
    canActivate: [
      (route) => {
        const router = inject(Router);
        const error = route.queryParamMap.get('error');
        return (
          !inject(Session).account() ||
          (error
            ? router.createUrlTree(['/account/identities'], { queryParams: { error } })
            : router.parseUrl('/projects'))
        );
      },
    ],
  },
  { path: '**', canMatch: [() => !inject(Session).account()], component: Login },
  {
    path: '',
    children: [
      { path: 'projects', loadChildren: features.projects },
      { path: 'namespaces', loadChildren: features.namespaces },
      { path: 'account', loadChildren: features.account },
      {
        path: 'admin',
        canActivate: [() => inject(Session).admin() || inject(Router).parseUrl('/projects')],
        loadChildren: features.admin,
      },
      { path: 'about', component: AboutPage },
      { path: 'help', component: HelpPage },
      { path: '**', component: NotFound },
    ],
  },
];
bootstrapApplication(App, {
  providers: [
    // The other pages' code loads after the first page, so opening them doesn't wait for it.
    provideRouter(routes, withPreloading(PreloadAllModules)),
    provideHttpClient(withNoXsrfProtection(), withInterceptors([management])),
    provideTheme(withThemeStorage()),
    provideSpartanHlm(),
    provideIconFiles(),
    { provide: DATE_PIPE_DEFAULT_OPTIONS, useValue: { dateFormat: 'MMM d, y, HH:mm' } },
    provideHlmSidebarConfig({ mobileBreakpoint: '767px', sidebarCookieName: 'fp_sidebar' }),
    provideTanStackQuery(
      () =>
        new QueryClient({
          defaultOptions: {
            // Long enough for a page to take over what was read ahead for it (Server.prefetch).
            queries: { retry: false, staleTime: 2000, refetchOnWindowFocus: true },
          },
        }),
    ),
    provideAppInitializer(() => {
      inject(Auth); // takes an invite out of the URL before anything waits for the server
      return inject(Session).refresh();
    }),
  ],
});
