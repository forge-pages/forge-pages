import { Routes } from '@angular/router';

import { Logout } from './logout/logout';
import { NotFound } from './not-found/not-found';
import { SignIn } from './sign-in/sign-in';

// Keep in sync with viewerui.Routes (server/internal/viewerui): only these paths fall back to index.html.
export const routes: Routes = [
  { path: '', component: SignIn, title: 'Sign in · forge-pages' },
  { path: 'logout', component: Logout, title: 'Sign out · forge-pages' },
  { path: '**', component: NotFound, title: 'Not found · forge-pages' },
];
