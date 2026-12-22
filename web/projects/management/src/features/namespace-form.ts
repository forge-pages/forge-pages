import { Component, computed, inject, input, linkedSignal, output } from '@angular/core';
import { FormField, form, pattern, required } from '@angular/forms/signals';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInput } from '@spartan-ng/helm/input';
import { applyServerErrors, Fields, fieldId } from '../core/forms';
import { State } from '../core/state';
import { Select, type Option } from '../core/select';
import { FormDialog } from '../core/ui';

// Enables or joins a namespace, wherever that is offered. `namespace` fixes which one.
@Component({
  selector: 'fp-namespace-form',
  imports: [Fields, FormDialog, FormField, HlmButton, HlmFieldImports, HlmInput, Select],
  template: `
    <fp-dialog
      [title]="namespace() ? verb() + ' ' + namespace() + '?' : 'Enable or join a namespace'"
      description="People who can write to its repositories may deploy sites here. Joining only vouches that you own the namespace; it grants no project rights."
      [pending]="s.pending()"
      (closed)="closed.emit()"
      (submitted)="save()"
    >
      @if (!namespace()) {
        <div hlmField>
          <label hlmFieldLabel [for]="ids.namespace + '-input'">Namespace</label>
          <input
            hlmInput
            autocomplete="off"
            spellcheck="false"
            placeholder="host/owner or host/group/subgroup"
            [id]="ids.namespace + '-input'"
            [formField]="fields.namespace"
            [fpInvalid]="fields.namespace"
            [fpInvalidId]="ids.namespace"
          />
          <fp-error [field]="fields.namespace" [id]="ids.namespace" />
          <p hlmFieldDescription>You need to own or administer it on the forge.</p>
        </div>
      }
      @if (identities().length > 1) {
        <fp-select label="Join with" [options]="options()" [formField]="fields.identity" />
      } @else if (identities().length) {
        <p class="text-muted-foreground">
          Joining as <span translate="no">{{ identities()[0] }}</span>.
        </p>
      }
      <button actions hlmBtn type="submit" [disabled]="fields().invalid()">{{ verb() }}</button>
    </fp-dialog>
  `,
})
export class NamespaceForm {
  readonly s = inject(State);
  readonly namespace = input('');
  readonly verb = input('Enable or join');
  readonly closed = output();
  readonly saved = output<string>();
  readonly model = linkedSignal(() => ({ namespace: this.namespace(), identity: '' }));
  readonly fields = form(this.model, (p) => {
    required(p.namespace, { message: 'Enter a namespace.' });
    pattern(p.namespace, /^\s*[^/\s]+(\/[^/]+)+\s*$/, { message: 'Use host/owner or host/group/subgroup.' });
  });
  readonly ids = { namespace: fieldId('namespace') };
  // Your identities on the namespace's forge; any that owns it can vouch for it.
  readonly identities = computed(
    () =>
      this.s.me
        .data()
        ?.identities.filter((i) => i.forge === this.model().namespace.trim().split('/')[0] && i.logged_in)
        .map((i) => i.forge + '/' + i.username) ?? [],
  );
  readonly options = computed<Option[]>(() => [
    { value: '', label: 'Every identity that owns it' },
    ...this.identities().map((id) => ({ value: id, label: id })),
  ]);
  save() {
    const { namespace, identity } = this.model();
    void this.s.write(
      this.s.api.post('/api/v1/namespaces', {
        body: {
          namespace: namespace.trim(),
          identity: this.identities().includes(identity) ? identity : undefined,
        },
      }),
      (v) => {
        this.saved.emit(v.namespace);
        this.closed.emit();
        return v.result === 'joined'
          ? 'Joined ' + v.namespace + '.'
          : v.result === 'already_member'
            ? 'You are already a member of ' + v.namespace + '.'
            : 'Enabled ' + v.namespace + '.';
      },
      // With a fixed namespace there is no field to point at.
      (e) =>
        !this.namespace() &&
        applyServerErrors(e, {
          invalid_namespace: this.fields.namespace,
          not_namespace_admin: this.fields.namespace,
        }),
    );
  }
}
