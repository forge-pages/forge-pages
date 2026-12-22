import { Component, computed, inject, input, output } from '@angular/core';
import { State } from '../core/state';
import { Select, type Option } from '../core/select';

// Narrows a list to one forge; pointless, so hidden, on a server that has only one.
@Component({
  selector: 'fp-forge-filter',
  imports: [Select],
  host: { class: 'min-w-0 flex-[1_1_9rem] empty:hidden sm:max-w-44' },
  template: `
    @if (options().length > 2 || value()) {
      <fp-select
        hideLabel
        label="Forge"
        [options]="options()"
        [value]="value() ?? ''"
        (valueChange)="changed.emit($event)"
      />
    }
  `,
})
export class ForgeFilter {
  readonly s = inject(State);
  readonly value = input<string>();
  readonly changed = output<string>();
  readonly options = computed<Option[]>(() => {
    const hosts = new Set([
      ...(this.s.forges.data() ?? []).map((f) => f.host),
      ...(this.value() ? [this.value()!] : []),
    ]);
    return [{ value: '', label: 'All forges' }, ...[...hosts].map((h) => ({ value: h, label: h }))];
  });
}
