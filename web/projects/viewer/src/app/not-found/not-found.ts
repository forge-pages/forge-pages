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
          <p hlmCardDescription>Open the site you wanted to visit again to sign in.</p>
        </div>
      </section>
    </fp-page>
  `,
})
export class NotFound {}
