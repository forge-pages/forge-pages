import { computed, inject, Injectable } from '@angular/core';
import {
  lucideBuilding2,
  lucideCircleHelp,
  lucideFingerprint,
  lucideFolderGit2,
  lucideMailPlus,
  lucideMonitorSmartphone,
  lucideShieldCheck,
  lucideUser,
  lucideUsers,
} from '@ng-icons/lucide';
import { Server } from './server';
import { Session } from './session';

// A page to go to; empty states use the same icons for the same things.
export type Destination = { label: string; url: string; icon: string };

export const navigationIcons = {
  lucideBuilding2,
  lucideCircleHelp,
  lucideFingerprint,
  lucideFolderGit2,
  lucideMailPlus,
  lucideMonitorSmartphone,
  lucideShieldCheck,
  lucideUser,
  lucideUsers,
};

// The pages in the sidebar, the account menu and quick navigation.
@Injectable({ providedIn: 'root' })
export class Navigation {
  private readonly session = inject(Session);
  private readonly server = inject(Server);
  readonly main: Destination[] = [
    { label: 'Projects', url: '/projects', icon: 'lucideFolderGit2' },
    { label: 'Namespaces', url: '/namespaces', icon: 'lucideBuilding2' },
  ];
  readonly admin = computed<Destination[]>(() =>
    this.session.admin()
      ? [
          { label: 'Accounts', url: '/admin/accounts', icon: 'lucideUsers' },
          { label: 'Invites', url: '/admin/invites', icon: 'lucideMailPlus' },
          ...(this.server.info.data()?.managed_tls
            ? [{ label: 'TLS', url: '/admin/tls', icon: 'lucideShieldCheck' }]
            : []),
        ]
      : [],
  );
  readonly help: Destination[] = [{ label: 'Help', url: '/help', icon: 'lucideCircleHelp' }];
  readonly account: Destination[] = [
    { label: 'Profile', url: '/account', icon: 'lucideUser' },
    { label: 'Identities', url: '/account/identities', icon: 'lucideFingerprint' },
    { label: 'Sessions', url: '/account/sessions', icon: 'lucideMonitorSmartphone' },
  ];
}
