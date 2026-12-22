import { inject, provideAppInitializer } from '@angular/core';
import { bootstrapApplication } from '@angular/platform-browser';
import { provideHttpClient, withInterceptors, withNoXsrfProtection } from '@angular/common/http';
import { provideRouter, Routes } from '@angular/router';
import { provideTanStackQuery, QueryClient } from '@tanstack/angular-query';
import { provideTheme, withThemeStorage } from 'dfx-theme';
import { provideSpartanHlm } from '@spartan-ng/helm/utils';
import { provideBrnButtonConfig } from '@spartan-ng/helm/button';
import { App, Login, HelpPage, AboutPage, NotFound } from './core/app';
import { State, management } from './core/state';

const routes: Routes = [
  { path: '', pathMatch: 'full', redirectTo: () => (inject(State).session() ? '/projects' : '/login') },
  {
    path: 'login',
    component: Login,
    canActivate: [() => !inject(State).session() || inject(State).router.parseUrl('/projects')],
  },
  { path: '**', canMatch: [() => !inject(State).session()], component: Login },
  {
    path: '',
    children: [
      { path: 'projects', loadChildren: () => import('./features/projects').then((m) => m.routes) },
      { path: 'namespaces', loadChildren: () => import('./features/namespaces').then((m) => m.routes) },
      { path: 'account', loadChildren: () => import('./features/account').then((m) => m.routes) },
      {
        path: 'admin',
        canActivate: [() => inject(State).admin() || inject(State).router.parseUrl('/projects')],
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
    // Buttons match the 36px inputs they sit next to; compact table actions opt into size="sm".
    provideBrnButtonConfig({ size: 'lg' }),
    provideTanStackQuery(
      () =>
        new QueryClient({
          defaultOptions: {
            queries: { retry: false, staleTime: 0, refetchOnWindowFocus: true },
            mutations: { retry: false, gcTime: 0 },
          },
        }),
    ),
    provideAppInitializer(() => inject(State).init()),
  ],
});
