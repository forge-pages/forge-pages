import { Component, computed, inject, signal } from '@angular/core';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInput } from '@spartan-ng/helm/input';
import { Logo } from '@shared/branding/logo';
import { Auth, loginError } from './auth';
import { message } from './errors';
import { About } from './pages';
import { Server } from './server';
import { ENDED } from './session';
import { Alert } from './ui';

@Component({
  imports: [About, Alert, HlmButton, HlmCardImports, HlmFieldImports, HlmInput, Logo],
  template: `
    <main class="bg-muted/40 flex min-h-svh items-start justify-center px-4 py-[8vh]">
      <section hlmCard class="w-full max-w-md border-t-[3px] border-t-(--brand-accent)">
        <div hlmCardHeader>
          <div class="flex items-center gap-2 text-base font-semibold tracking-tight">
            <fp-logo class="h-7 w-5" /> forge-pages
          </div>
          <h1 hlmCardTitle class="pt-4 text-2xl">Sign in</h1>
        </div>
        <div hlmCardContent class="grid gap-4">
          @if (server.info.data()?.unclaimed) {
            <fp-alert>This instance is unclaimed. The first person to sign in becomes its admin.</fp-alert>
          }
          @if (error) {
            <fp-alert tone="error">{{ loginError(error) }}</fp-alert>
          }
          @if (ended) {
            <fp-alert tone="info" role="status"
              >Your session ended. Sign in again to continue where you left off.</fp-alert
            >
          }
          @if (auth.invite() === null) {
            <fp-alert tone="error">Invalid invite. Enter the code by hand.</fp-alert>
          }
          @if (inviting()) {
            <div hlmField>
              <label hlmFieldLabel for="invite-code">Invite code</label>
              <input
                hlmInput
                id="invite-code"
                type="password"
                autocomplete="off"
                [value]="auth.invite() ?? ''"
                (input)="auth.invite.set($event.target.value)"
              />
            </div>
          }
          @for (f of server.loginForges(); track f.host) {
            <button class="w-full" hlmBtn size="lg" [disabled]="server.pending()" (click)="auth.login(f.host)">
              Continue with {{ f.host }}
            </button>
          } @empty {
            @if (server.forges.error(); as problem) {
              <fp-alert tone="error">{{ message(problem) }}</fp-alert>
              <button hlmBtn variant="outline" (click)="server.refresh()">Try again</button>
            } @else if (!server.forges.isPending()) {
              <fp-alert>No forge has login configured. Ask the operator to set up forge OAuth.</fp-alert>
            }
          }
          @if (!inviting() && !server.info.data()?.unclaimed && server.loginForges().length) {
            <button hlmBtn variant="link" size="sm" class="justify-self-center" (click)="invited.set(true)">
              I have an invite
            </button>
          }
        </div>
        <div hlmCardFooter class="border-t pt-6">
          <details class="w-full sm:hidden">
            <summary class="cursor-pointer">Sign in from a terminal</summary>
            <fp-about commandId="mobile-command" class="mt-3 block" />
          </details>
          <fp-about class="hidden w-full sm:block" />
        </div>
      </section>
    </main>
  `,
})
export class Login {
  readonly auth = inject(Auth);
  readonly server = inject(Server);
  readonly loginError = loginError;
  readonly message = message;
  readonly error = new URLSearchParams(location.search).get('error');
  readonly ended = sessionStorage.getItem(ENDED) === '1';
  // Only new accounts need an invite: the field appears for an invite link, a rejected code or on request.
  readonly invited = signal(this.auth.invite() !== '' || !!this.error?.includes('invite'));
  readonly inviting = computed(() => this.invited() && !this.server.info.data()?.unclaimed);
  constructor() {
    sessionStorage.removeItem(ENDED);
  }
}
