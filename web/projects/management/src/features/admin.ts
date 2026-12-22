import { Routes } from '@angular/router';
import { Accounts } from './accounts';
import { Invites } from './invites';
import { TLS } from './tls';

export const routes: Routes = [
  { path: 'accounts', component: Accounts },
  { path: 'invites', component: Invites },
  { path: 'tls', component: TLS },
  { path: 'tls/:host', component: TLS },
];
