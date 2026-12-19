import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  Injector,
  OnInit,
  afterNextRender,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { Title } from '@angular/platform-browser';
import { ActivatedRoute } from '@angular/router';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideCircleAlert, lucideLogOut } from '@ng-icons/lucide';
import { HlmAlertImports } from '@spartan-ng/helm/alert';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';

import { Page } from '../shell/page';
import { BrowserLocation } from '../viewer/browser-location';
import { ViewerApi, ViewerApiError } from '../viewer/viewer-api';
import type { ViewerIdentity, ViewerLogoutInfo, ViewerLogoutScope } from '../viewer/viewer-types';

export type LogoutView = 'loading' | 'choose' | 'done' | 'error';

/**
 * /auth/viewer/logout[?ticket=…]: reached from /.forge-pages/logout on a protected site. Signing out of one
 * site ends its sessions and pauses automatic sign-in for it; signing out everywhere ends every viewer session
 * of this browser. Both are CSRF-protected POSTs.
 */
@Component({
  selector: 'fp-logout',
  imports: [Page, NgIcon, HlmAlertImports, HlmButtonImports, HlmCardImports, HlmSpinnerImports],
  providers: [provideIcons({ lucideCircleAlert, lucideLogOut })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <fp-page>
      <section hlmCard [attr.aria-busy]="view() === 'loading'" data-testid="logout">
        @switch (view()) {
          @case ('loading') {
            <div hlmCardHeader>
              <h1 hlmCardTitle #heading tabindex="-1" class="outline-none">Sign out</h1>
            </div>
            <div hlmCardContent class="flex justify-center py-4" role="status">
              <hlm-spinner aria-label="Loading" />
            </div>
          }
          @case ('choose') {
            <div hlmCardHeader>
              <h1 hlmCardTitle #heading tabindex="-1" class="outline-none">Sign out</h1>
              <p hlmCardDescription>
                @if (info(); as site) {
                  Sign out of <span class="font-medium break-all text-foreground">{{ site.host }}</span>, or end every
                  forge-pages viewer session in this browser.
                } @else {
                  You are already signed out of that site. You can still end every forge-pages viewer session in this
                  browser.
                }
              </p>
            </div>
            <div hlmCardContent class="flex flex-col gap-3">
              @if (identities().length > 0) {
                <p class="text-muted-foreground text-sm" data-testid="identities">
                  Signed in as
                  @for (identity of identities(); track identity.forge + identity.username; let last = $last) {
                    <span class="font-medium text-foreground">{{ identity.username }}</span> on {{ identity.forge
                    }}{{ last ? '.' : ',' }}
                  }
                </p>
              }
              @if (info(); as site) {
                <button hlmBtn type="button" class="w-full" [disabled]="busy()" (click)="logout('policy')">
                  <ng-icon name="lucideLogOut" />
                  Sign out of this site
                </button>
              }
              <button
                hlmBtn
                [variant]="info() ? 'outline' : 'default'"
                type="button"
                class="w-full"
                [disabled]="busy()"
                (click)="logout('all')"
              >
                Sign out everywhere
              </button>
            </div>
          }
          @case ('done') {
            <div hlmCardHeader>
              <h1 hlmCardTitle #heading tabindex="-1" class="outline-none">You're signed out</h1>
              <p hlmCardDescription role="status">
                @if (scope() === 'all') {
                  Every forge-pages viewer session in this browser has ended.
                } @else {
                  Next time you open the site, you can choose which account to use.
                }
              </p>
            </div>
            @if (info()?.return_url; as url) {
              <div hlmCardFooter>
                <a hlmBtn variant="outline" class="w-full" [href]="url">Back to the site</a>
              </div>
            }
          }
          @case ('error') {
            <div hlmCardHeader>
              <h1 hlmCardTitle #heading tabindex="-1" class="outline-none">Couldn't sign out</h1>
            </div>
            <div hlmCardContent class="flex flex-col gap-3">
              <div hlmAlert variant="destructive" role="alert">
                <ng-icon name="lucideCircleAlert" />
                <p hlmAlertDescription>{{ errorMessage() }}</p>
              </div>
              <button hlmBtn variant="outline" type="button" class="w-full" (click)="ngOnInit()">Try again</button>
            </div>
          }
        }
      </section>
    </fp-page>
  `,
})
export class Logout implements OnInit {
  private readonly api = inject(ViewerApi);
  private readonly location = inject(BrowserLocation);
  private readonly route = inject(ActivatedRoute);
  private readonly title = inject(Title);
  private readonly injector = inject(Injector);

  protected readonly view = signal<LogoutView>('loading');
  protected readonly info = signal<ViewerLogoutInfo | undefined>(undefined);
  protected readonly identities = signal<ViewerIdentity[]>([]);
  protected readonly scope = signal<ViewerLogoutScope>('policy');
  protected readonly busy = signal(false);
  protected readonly errorMessage = signal('');
  private readonly heading = viewChild<ElementRef<HTMLElement>>('heading');
  private ticket = '';

  async ngOnInit(): Promise<void> {
    this.ticket = this.route.snapshot.queryParamMap.get('ticket') ?? '';
    this.show('loading');
    try {
      const session = await this.api.session(true);
      this.identities.set(session.identities ?? []);
      if (this.ticket) {
        try {
          this.info.set(await this.api.logoutInfo(this.ticket));
        } catch (err) {
          if (!(err instanceof ViewerApiError && err.code === 'logout_ticket_not_found')) {
            throw err;
          }
          this.ticket = '';
        }
      }
      this.show('choose');
    } catch (err) {
      this.fail(err);
    }
  }

  protected async logout(scope: ViewerLogoutScope): Promise<void> {
    this.busy.set(true);
    this.scope.set(scope);
    try {
      const { redirect_url } = await this.api.logout(scope, this.ticket || undefined);
      this.identities.set([]);
      if (redirect_url) {
        this.location.assign(redirect_url);
        return;
      }
      this.show('done');
    } catch (err) {
      if (err instanceof ViewerApiError && err.code === 'logout_ticket_not_found') {
        // Already gone: the outcome the viewer asked for.
        this.show('done');
        return;
      }
      this.fail(err);
    } finally {
      this.busy.set(false);
    }
  }

  private fail(err: unknown): void {
    this.errorMessage.set(
      err instanceof ViewerApiError && err.code !== 'network_error'
        ? 'The server could not sign you out. Try again.'
        : 'The server could not be reached. Check your connection and try again.',
    );
    this.show('error');
  }

  private show(view: LogoutView): void {
    this.view.set(view);
    this.title.setTitle(`${view === 'done' ? 'Signed out' : 'Sign out'} · forge-pages`);
    afterNextRender(() => this.heading()?.nativeElement.focus(), { injector: this.injector });
  }
}
