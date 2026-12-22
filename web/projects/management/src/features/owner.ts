import { Component, computed, inject, input, linkedSignal } from '@angular/core';
import { State } from '../core/state';
import { Select, type Option } from '../core/ui';

// Which linked identity vouches for a namespace; hidden when none is signed in on that forge.
@Component({
  selector: 'fp-owner',
  imports: [Select],
  host: { class: 'block min-w-0 empty:hidden' },
  template: `
    @if (identities().length) {
      <fp-select label="Owner identity" [options]="options()" [(value)]="choice" />
    }
  `,
})
export class Owner {
  readonly namespace = input.required<string>();
  readonly state = inject(State);
  readonly identities = computed(
    () =>
      this.state.me
        .data()
        ?.identities.filter((i) => i.forge === this.namespace().split('/')[0] && i.logged_in)
        .map((i) => i.forge + '/' + i.username) ?? [],
  );
  readonly options = computed<Option[]>(() => [
    ...(this.identities().length > 1 ? [{ value: '', label: 'All eligible identities' }] : []),
    ...this.identities().map((id) => ({ value: id, label: id })),
  ]);
  readonly choice = linkedSignal(() => (this.identities().length === 1 ? this.identities()[0] : ''));
}
