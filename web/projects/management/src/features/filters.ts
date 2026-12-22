import { Component, computed, inject, input, output } from '@angular/core';
import { Server } from '../core/server';
import { Select, type Option } from '../core/select';
import { HlmInput } from '@spartan-ng/helm/input';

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
  private readonly server = inject(Server);
  readonly value = input<string>();
  readonly changed = output<string>();
  readonly options = computed<Option[]>(() => {
    const hosts = new Set([
      ...(this.server.forges.data() ?? []).map((f) => f.host),
      ...(this.value() ? [this.value()!] : []),
    ]);
    return [{ value: '', label: 'All forges' }, ...[...hosts].map((h) => ({ value: h, label: h }))];
  });
}

// Narrows a list to one namespace, typed in full; applied on Enter or when the field loses focus.
@Component({
  selector: 'fp-namespace-filter',
  imports: [HlmInput],
  host: { class: 'min-w-0 flex-[1_1_9rem] sm:max-w-44' },
  template: `
    <input
      #field
      hlmInput
      aria-label="Namespace"
      placeholder="Any namespace"
      [value]="value() ?? ''"
      (change)="changed.emit(field.value)"
    />
  `,
})
export class NamespaceFilter {
  readonly value = input<string>();
  readonly changed = output<string>();
}
