import { Component, computed, inject, input, linkedSignal } from '@angular/core';
import { State } from '../core/state';

@Component({
  selector: 'fp-owner',
  template: `
    @if (identities().length) {
      <label
        >Owner identity<select #owner [value]="choice()" (change)="choice.set(owner.value)">
          @if (identities().length > 1) {
            <option value="">All eligible identities</option>
          }
          @for (id of identities(); track id) {
            <option [value]="id" [selected]="choice() === id">{{ id }}</option>
          }
        </select></label
      >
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
  readonly choice = linkedSignal(() => (this.identities().length === 1 ? this.identities()[0] : ''));
}
