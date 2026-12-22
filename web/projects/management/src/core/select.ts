import {
  afterRenderEffect,
  booleanAttribute,
  Component,
  computed,
  ElementRef,
  inject,
  input,
  model,
} from '@angular/core';
import { HlmLabel } from '@spartan-ng/helm/label';
import { HlmSelectImports } from '@spartan-ng/helm/select';

export type Option = { value: string; label: string };
let selects = 0;

// A labelled Spartan select bound to a string. It is a Signal Forms value control, so [formField] binds it
// directly; otherwise use [value] and (valueChange). The option with value '' is the placeholder ("default").
// Field errors reach the trigger through `invalid` and `describedBy`, the same attributes Invalid sets.
@Component({
  selector: 'fp-select',
  imports: [HlmSelectImports, HlmLabel],
  host: { class: 'grid min-w-0 gap-2' },
  template: `
    <label hlmLabel [for]="id" [class.sr-only]="hideLabel()">{{ label() }}</label>
    <hlm-select
      [value]="value()"
      (valueChange)="value.set($event ?? '')"
      [itemToString]="toLabel"
      [disabled]="disabled()"
    >
      <hlm-select-trigger class="w-full" [buttonId]="id" [forceInvalid]="invalid()">
        <hlm-select-value [placeholder]="placeholder()" />
      </hlm-select-trigger>
      <hlm-select-content *hlmSelectPortal>
        @for (o of options(); track o.value) {
          <hlm-select-item [value]="o.value">{{ o.label }}</hlm-select-item>
        }
      </hlm-select-content>
    </hlm-select>
  `,
})
export class Select {
  readonly label = input.required<string>();
  readonly hideLabel = input(false, { transform: booleanAttribute });
  readonly options = input.required<Option[]>();
  readonly value = model('');
  readonly disabled = input(false);
  readonly invalid = input(false);
  readonly describedBy = input<string | null>(null);
  readonly id = 'fp-select-' + ++selects;
  readonly placeholder = computed(() => this.options().find((o) => o.value === '')?.label ?? '');
  readonly toLabel = (v: string) => this.options().find((o) => o.value === v)?.label ?? v;
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  constructor() {
    afterRenderEffect(() => {
      const trigger = this.host.nativeElement.querySelector('[data-slot=select-trigger]');
      const invalid = this.invalid();
      const describedBy = this.describedBy();
      if (!trigger) return;
      trigger.toggleAttribute('aria-invalid', invalid);
      if (invalid) trigger.setAttribute('aria-invalid', 'true');
      if (describedBy && invalid) trigger.setAttribute('aria-describedby', describedBy);
      else trigger.removeAttribute('aria-describedby');
    });
  }
}
