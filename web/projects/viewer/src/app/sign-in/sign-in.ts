import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  Injector,
  OnInit,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { FormField, form, maxLengthError, required, submit, validate } from '@angular/forms/signals';
import { Title } from '@angular/platform-browser';
import { ActivatedRoute } from '@angular/router';
import { injectQuery } from '@tanstack/angular-query';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideCircleAlert,
  lucideKeyRound,
  lucideLockKeyhole,
  lucideRotateCw,
  lucideUserRound,
} from '@ng-icons/lucide';
import { HlmAlertImports } from '@spartan-ng/helm/alert';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';

import { Page } from '../shell/page';
import { BrowserLocation } from '../viewer/browser-location';
import { showView } from '../shell/show-view';
import { ViewerApi, once, toApiError } from '../viewer/viewer-api';
import type { ViewerTransaction } from '../viewer/viewer-types';

/** What the page currently shows. Each view has one heading, which receives focus when it appears. */
export type SignInView =
  | 'loading'
  | 'redirecting'
  | 'expired'
  | 'password'
  | 'private'
  | 'denied'
  | 'unavailable'
  | 'login-unavailable'
  | 'error';

/** The server's password limit in UTF-8 bytes (apitypes.MaxPasswordBytes in libs/apitypes/access.go). */
const MAX_PASSWORD_BYTES = 256;

/** Messages for `?error=` after the forge redirected back. */
const OAUTH_ERRORS: Record<string, string> = {
  oauth_denied: 'Sign-in was cancelled on the forge. Try again when you are ready.',
  oauth_failed: 'Sign-in with the forge did not complete. Try again.',
};

@Component({
  selector: 'fp-sign-in',
  imports: [
    Page,
    FormField,
    NgIcon,
    HlmAlertImports,
    HlmButtonImports,
    HlmCardImports,
    HlmFieldImports,
    HlmInputImports,
    HlmSpinnerImports,
  ],
  providers: [provideIcons({ lucideCircleAlert, lucideKeyRound, lucideLockKeyhole, lucideRotateCw, lucideUserRound })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './sign-in.html',
})
export class SignIn implements OnInit {
  private readonly api = inject(ViewerApi);
  private readonly location = inject(BrowserLocation);
  private readonly route = inject(ActivatedRoute);
  private readonly title = inject(Title);
  private readonly injector = inject(Injector);
  private readonly destroyRef = inject(DestroyRef);

  protected readonly view = signal<SignInView>('loading');
  private readonly txId = this.route.snapshot.queryParamMap.get('tx') ?? '';
  /** What the site asks for. load() reads it, again after its access settings changed. */
  private readonly transaction = injectQuery(() => ({
    ...once,
    queryKey: ['transaction', this.txId],
    queryFn: () => this.api.transaction(this.txId),
    enabled: false,
    gcTime: 0,
  }));
  protected readonly tx = computed(() => this.transaction.data());
  /** A one-off notice above the current view, such as a cancelled forge sign-in. */
  protected readonly notice = signal<string | undefined>(undefined);
  protected readonly busy = signal(false);
  protected readonly errorMessage = signal('');
  /** Epoch milliseconds until which password attempts or retries are throttled. */
  private readonly blockedUntil = signal(0);
  private readonly now = signal(Date.now());
  protected readonly waitSeconds = computed(() => Math.max(0, Math.ceil((this.blockedUntil() - this.now()) / 1000)));

  protected readonly forgeName = computed(() => this.tx()?.forge?.name || this.tx()?.forge?.host || 'your forge');
  protected readonly host = computed(() => this.tx()?.host ?? '');

  protected readonly model = signal({ password: '' });
  protected readonly passwordForm = form(this.model, (path) => {
    required(path.password, { message: 'Enter the password.' });
    // The server counts bytes (apitypes.MaxPasswordBytes), so multi-byte characters count more than once.
    validate(path.password, ({ value }) =>
      new TextEncoder().encode(value()).length > MAX_PASSWORD_BYTES
        ? maxLengthError(MAX_PASSWORD_BYTES, { message: `Passwords are at most ${MAX_PASSWORD_BYTES} bytes.` })
        : null,
    );
  });

  /** What is wrong with the password, from the checks above or from the server. */
  protected readonly passwordError = computed(() => {
    const field = this.passwordForm.password();
    return field.touched() ? field.errors()[0]?.message : undefined;
  });

  private readonly heading = viewChild<ElementRef<HTMLElement>>('heading');
  private readonly passwordInput = viewChild<ElementRef<HTMLInputElement>>('passwordInput');
  /** Consecutive reloads after `mode_changed`, so a flapping policy can't loop forever. */
  private reloads = 0;
  private timer: ReturnType<typeof setInterval> | undefined;

  constructor() {
    this.destroyRef.onDestroy(() => clearInterval(this.timer));
  }

  async ngOnInit(): Promise<void> {
    if (!this.txId) {
      this.show('expired');
      return;
    }
    await this.load(this.route.snapshot.queryParamMap.get('error'));
  }

  /** Fetch the transaction and show what it needs; continue on its own when nothing is needed. */
  private async load(oauthError?: string | null): Promise<void> {
    try {
      await this.api.session();
      const { data } = await this.transaction.refetch({ throwOnError: true });
      const tx = data!;
      if (tx.mode === 'public') {
        await this.complete(); // also after a failed forge sign-in: the site needs none any more
        return;
      }
      if (oauthError) {
        // Coming back from a failed forge sign-in: never loop into another automatic attempt.
        this.notice.set(OAUTH_ERRORS[oauthError] ?? OAUTH_ERRORS['oauth_failed']);
        this.showForMode(tx);
        return;
      }
      if (tx.auto_continue) {
        await this.complete();
        return;
      }
      this.showForMode(tx);
    } catch (err) {
      this.fail(err);
    }
  }

  /** Continue with an existing central grant or forge login. */
  protected async complete(): Promise<void> {
    this.busy.set(true);
    try {
      const { redirect_url } = await this.api.complete(this.txId);
      this.reloads = 0;
      this.leave(redirect_url);
    } catch (err) {
      this.fail(err);
    } finally {
      this.busy.set(false);
    }
  }

  protected submitPassword(event: Event): void {
    event.preventDefault();
    if (this.busy() || this.waitSeconds() > 0) {
      return;
    }
    const errors = this.passwordForm.password().errors();
    void submit(this.passwordForm, {
      // A password the server rejected may be sent again: the site's password can have changed since.
      ignoreValidators: errors.every((e) => e.kind === 'server') ? 'all' : 'none',
      action: async ({ password }) => {
        this.busy.set(true);
        try {
          const { redirect_url } = await this.api.password(this.txId, password().value());
          this.reloads = 0;
          this.model.set({ password: '' });
          this.leave(redirect_url);
        } catch (err) {
          if (toApiError(err).code === 'invalid_password') {
            this.show('password', 'password');
            return { kind: 'server', message: 'That password is not correct.', fieldTree: password };
          }
          this.fail(err);
        } finally {
          this.busy.set(false);
        }
        return undefined;
      },
    });
  }

  /** Start forge sign-in. With switchAccount the server forgets the current forge login first. */
  protected async signInWithForge(switchAccount: boolean): Promise<void> {
    this.busy.set(true);
    try {
      const { authorize_url } = await this.api.startOAuth(this.txId, switchAccount);
      this.view.set('redirecting');
      this.location.assign(authorize_url);
    } catch (err) {
      this.busy.set(false);
      this.fail(err);
    }
  }

  protected async retry(): Promise<void> {
    if (this.waitSeconds() > 0) {
      return;
    }
    this.notice.set(undefined);
    this.reloads = 0;
    this.show('loading');
    await this.ngOnInit();
  }

  /** The site's access settings changed while this page was open: start over with the new ones. */
  private async modeChanged(): Promise<void> {
    if (++this.reloads > 2) {
      this.errorMessage.set("This site's access settings keep changing. Try again in a moment.");
      this.show('error');
      return;
    }
    this.notice.set("This site's access settings changed. Continue with the new ones.");
    this.passwordForm().reset({ password: '' });
    this.busy.set(false);
    await this.load();
  }

  private showForMode(tx: ViewerTransaction): void {
    if (tx.mode === 'password') {
      this.show('password');
    } else if (tx.login_available === false) {
      this.show('login-unavailable');
    } else {
      this.show('private');
    }
  }

  private leave(url: string): void {
    this.view.set('redirecting');
    showView(this.title, 'Opening site', this.injector);
    this.location.replace(url);
  }

  private fail(err: unknown): void {
    const e = toApiError(err);
    switch (e.code) {
      case 'transaction_not_found':
      case 'transaction_browser_mismatch':
        this.show('expired');
        return;
      case 'password_required':
        this.show('password');
        return;
      case 'too_many_attempts':
        this.throttle(e.retryAfter ?? 60);
        this.show('password', 'password');
        return;
      case 'login_required':
        this.show('private');
        return;
      case 'forge_login_expired':
        this.notice.set(`Your ${this.forgeName()} sign-in has expired. Sign in again to continue.`);
        this.show('private');
        return;
      case 'access_denied':
        this.show('denied');
        return;
      case 'forge_unavailable':
        this.throttle(e.retryAfter ?? 5);
        this.show('unavailable');
        return;
      case 'viewer_login_unavailable':
        this.show('login-unavailable');
        return;
      case 'mode_changed':
        void this.modeChanged();
        return;
      default:
        this.errorMessage.set(
          e.code === 'network_error'
            ? 'The server could not be reached. Check your connection and try again.'
            : 'Something went wrong. Try again.',
        );
        this.show('error');
    }
  }

  private throttle(seconds: number): void {
    this.blockedUntil.set(Date.now() + seconds * 1000);
    this.now.set(Date.now());
    clearInterval(this.timer);
    this.timer = setInterval(() => {
      this.now.set(Date.now());
      if (this.waitSeconds() === 0) {
        clearInterval(this.timer);
      }
    }, 1000);
  }

  private static readonly TITLES: Record<SignInView, string> = {
    loading: 'Signing in',
    redirecting: 'Opening site',
    expired: 'Sign-in link expired',
    password: 'Password required',
    private: 'Sign in',
    denied: 'Access denied',
    unavailable: 'Try again',
    'login-unavailable': 'Sign-in unavailable',
    error: 'Something went wrong',
  };

  /** Switch views and move focus, so screen readers announce the new state. */
  private show(view: SignInView, focus: 'heading' | 'password' = 'heading'): void {
    const changed = this.view() !== view;
    this.view.set(view);
    showView(
      this.title,
      SignIn.TITLES[view],
      this.injector,
      !changed && focus === 'heading'
        ? undefined
        : () => {
            if (focus === 'password') {
              const input = this.passwordInput()?.nativeElement;
              input?.focus();
              input?.select();
            } else {
              this.heading()?.nativeElement.focus();
            }
          },
    );
  }
}
