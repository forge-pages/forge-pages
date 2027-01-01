import { Component, inject, input } from '@angular/core';
import { RouterLink } from '@angular/router';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmInputGroupImports } from '@spartan-ng/helm/input-group';
import { HlmKbdImports } from '@spartan-ng/helm/kbd';
import { HlmLabelImports } from '@spartan-ng/helm/label';
import { Copy } from './clipboard';
import { Navigation } from './navigation';
import { Server } from './server';
import { Empty, PageHeader } from './ui';

// The version and how to sign in from the terminal.
@Component({
  selector: 'fp-about',
  imports: [Copy, HlmInputGroupImports, HlmLabelImports],
  template: `
    <div class="grid gap-3">
      <h2 class="text-base font-semibold">forge-pages · {{ server.info.data()?.version }}</h2>
      <p class="text-muted-foreground">Host static sites and pull request previews from your Git repositories.</p>
      <label hlmLabel [for]="commandId()">Sign in from the terminal</label>
      <hlm-input-group>
        <input hlmInputGroupInput [id]="commandId()" readonly class="font-mono" [value]="server.loginCommand()" />
        <hlm-input-group-addon align="inline-end">
          <button hlmInputGroupButton [fpCopy]="server.loginCommand()">Copy command</button>
        </hlm-input-group-addon>
      </hlm-input-group>
    </div>
  `,
})
export class About {
  readonly commandId = input('login-command');
  readonly server = inject(Server);
}

@Component({
  selector: 'fp-help',
  imports: [About, HlmCardImports, HlmKbdImports, PageHeader],
  template: `
    <div class="grid gap-5">
      <fp-page-header title="Help"
        ><p description>Shortcuts, guides and how to reach this server from the terminal.</p>
      </fp-page-header>
      <section hlmCard>
        <div hlmCardHeader>
          <h2 hlmCardTitle>Guides</h2>
          <p hlmCardDescription>
            Uploads and builds run in CI or the <code>git pages</code> CLI. The dashboard and the terminal UI manage the
            same server.
          </p>
        </div>
        <ul hlmCardContent class="grid list-disc ps-9 text-xs [&_a]:inline-block [&_a]:py-1">
          <li><a href="https://github.com/forge-pages/forge-pages/blob/main/docs/guides/ci.md">CI setup guide</a></li>
          <li>
            <a href="https://github.com/forge-pages/forge-pages/blob/main/docs/guides/custom-domains.md"
              >Set up custom domains</a
            >
          </li>
          <li>
            <a href="/help#terminal" (click)="$event.preventDefault(); terminal.focus()">Sign in from the terminal</a>
          </li>
          <li>
            <a href="https://github.com/forge-pages/forge-pages/blob/main/docs/guides/operator.md">Operator guide</a>
          </li>
          <li>
            <a href="https://github.com/forge-pages/forge-pages/blob/main/docs/spec/12-web-management.md"
              >Dashboard reference</a
            >
          </li>
        </ul>
      </section>
      <section hlmCard>
        <div hlmCardHeader><h2 hlmCardTitle>Keyboard</h2></div>
        <dl hlmCardContent class="grid grid-cols-[max-content_1fr] items-center gap-x-6 gap-y-3 text-xs">
          <dt><kbd hlmKbd>Ctrl K</kbd> or <kbd hlmKbd>⌘ K</kbd></dt>
          <dd>Open quick navigation for pages, projects, namespaces and actions</dd>
          <dt><kbd hlmKbd>Ctrl B</kbd> or <kbd hlmKbd>⌘ B</kbd></dt>
          <dd>Show or hide the navigation</dd>
          <dt><kbd hlmKbd>Esc</kbd></dt>
          <dd>Close a dialog or the navigation sheet</dd>
          <dt><kbd hlmKbd>Tab</kbd></dt>
          <dd>Move between controls. The first stop skips to the main content.</dd>
        </dl>
      </section>
      <section #terminal hlmCard tabindex="-1" class="focus-visible:ring-2 focus-visible:ring-ring" id="terminal">
        <div hlmCardContent><fp-about /></div>
      </section>
    </div>
  `,
})
export class HelpPage {}

@Component({
  imports: [Copy, RouterLink, HlmButton, About, HlmCardImports, PageHeader],
  template: `<div class="grid gap-5">
    <fp-page-header title="About"><a actions routerLink="/help" hlmBtn variant="outline">Help</a></fp-page-header>
    <div class="flex flex-wrap gap-3">
      <button
        hlmBtn
        variant="outline"
        class="h-auto whitespace-normal break-all"
        [fpCopy]="server.url()"
        copyLabel="server address"
      >
        {{ server.url() }}
      </button>
      @if (server.info.data()?.version; as version) {
        <button hlmBtn variant="outline" [fpCopy]="version" copyLabel="version">Copy version {{ version }}</button>
      }
    </div>
    <section hlmCard>
      <div hlmCardContent><fp-about /></div>
    </section>
  </div>`,
})
export class AboutPage {
  readonly server = inject(Server);
}

// i(lucideMapPinOff)
@Component({
  imports: [RouterLink, HlmButton, Empty, PageHeader],
  template: `
    <div class="grid gap-5">
      <fp-page-header title="Page not found" />
      <fp-empty icon="lucideMapPinOff" title="Nothing at this address"
        >This page doesn't exist or is no longer available. <a actions hlmBtn routerLink="/projects">Open projects</a>
        <button links hlmBtn variant="outline" (click)="navigation.quickNavigation.next()">Quick navigation</button>
      </fp-empty>
    </div>
  `,
})
export class NotFound {
  readonly navigation = inject(Navigation);
}
