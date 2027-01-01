import { ChangeDetectionStrategy, Component } from '@angular/core';
import { HlmCardImports } from '@spartan-ng/helm/card';

import { Page } from '../shell/page';

@Component({
  selector: 'fp-not-found',
  imports: [Page, HlmCardImports],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <fp-page>
      <section hlmCard>
        <div hlmCardHeader>
          <h1 hlmCardTitle>Page not found</h1>
          <p hlmCardDescription>Reopen the original protected site to get a fresh sign-in link.</p>
        </div>
      </section>
    </fp-page>
  `,
})
export class NotFound {}
