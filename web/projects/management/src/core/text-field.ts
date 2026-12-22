import { Component, computed, ElementRef, input, viewChild } from '@angular/core';
import { FormField, type FieldTree } from '@angular/forms/signals';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideTriangleAlert } from '@ng-icons/lucide';
import { HlmField, HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInput } from '@spartan-ng/helm/input';
import { fieldId, visibleErrors } from './forms';

// A labelled Spartan input bound to a Signal Forms field, with its error announced below and referenced by the
// input. A projected <p hlmFieldDescription> goes last.
@Component({
  selector: 'fp-text-field',
  imports: [FormField, HlmFieldImports, HlmInput, NgIcon],
  providers: [provideIcons({ lucideTriangleAlert })],
  hostDirectives: [HlmField],
  template: `
    <label hlmFieldLabel [for]="id">{{ label() }}</label>
    <input
      #control
      hlmInput
      spellcheck="false"
      [id]="id"
      [type]="type()"
      [placeholder]="placeholder()"
      [autocomplete]="autocomplete()"
      [attr.inputmode]="inputmode() ?? null"
      [formField]="field()"
      [attr.aria-invalid]="invalid() ? 'true' : null"
      [aria-describedby]="invalid() ? id + '-error' : null"
    />
    @if (invalid()) {
      <hlm-field-error forceShow class="flex items-start gap-1.5" [id]="id + '-error'">
        <ng-icon name="lucideTriangleAlert" size="14" class="mt-px shrink-0" aria-hidden="true" />
        <span>
          @for (e of field()().errors(); track $index) {
            {{ e.message }}
          }
        </span>
      </hlm-field-error>
    }
    <ng-content />
  `,
})
export class TextField {
  readonly label = input.required<string>();
  readonly field = input.required<FieldTree<string>>();
  readonly type = input<'text' | 'password'>('text');
  readonly placeholder = input('');
  readonly autocomplete = input<'off' | 'new-password'>('off');
  readonly inputmode = input<'numeric'>();
  readonly id = fieldId('text');
  readonly invalid = computed(() => visibleErrors(this.field()));
  private readonly control = viewChild.required<ElementRef<HTMLInputElement>>('control');
  focus(options?: FocusOptions) {
    this.control().nativeElement.focus(options);
  }
}
