import { inject, provideAppInitializer } from '@angular/core';
import { DATE_PIPE_DEFAULT_OPTIONS } from '@angular/common';
import { bootstrapApplication } from '@angular/platform-browser';
import { provideHttpClient, withInterceptors, withNoXsrfProtection } from '@angular/common/http';
import { provideRouter, Router, Routes } from '@angular/router';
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
      { path: 'projects', loadChildren: () => import('./features/projects').then((m) => m.routes) },
      { path: 'namespaces', loadChildren: () => import('./features/namespaces').then((m) => m.routes) },
      { path: 'account', loadChildren: () => import('./features/account').then((m) => m.routes) },
      {
        path: 'admin',
        canActivate: [() => inject(Session).admin() || inject(Router).parseUrl('/projects')],
        loadChildren: () => import('./features/admin').then((m) => m.routes),
      },
      { path: 'about', component: AboutPage },
      { path: 'help', component: HelpPage },
      { path: '**', component: NotFound },
    ],
  },
];
bootstrapApplication(App, {
  providers: [
    provideRouter(routes),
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
            queries: { retry: false, staleTime: 0, refetchOnWindowFocus: true },
          },
        }),
    ),
    provideAppInitializer(() => {
      inject(Auth); // takes an invite out of the URL before anything waits for the server
      return inject(Session).refresh();
    }),
  ],
});
