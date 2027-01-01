import { Component, computed, inject, input, linkedSignal, output } from '@angular/core';
import { FormField, form, pattern, required } from '@angular/forms/signals';
import { HlmButton } from '@spartan-ng/helm/button';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { applyServerErrors } from '../core/forms';
import { namespaceChanges, Server } from '../core/server';
import { Select, type Option } from '../core/select';
import { TextField } from '../core/text-field';
import { FormDialog } from '../core/ui';

// Enables or joins a namespace, wherever that is offered. `namespace` fixes which one.
@Component({
  selector: 'fp-namespace-form',
  imports: [FormDialog, FormField, HlmButton, HlmFieldImports, Select, TextField],
  template: `
    <fp-dialog
      [title]="namespace() ? verb() + ' ' + namespace() + '?' : 'Enable or join a namespace'"
      description="People who can write to its repositories may deploy sites here. Joining only vouches that you own the namespace; it grants no project rights."
      [pending]="server.pending()"
      (closed)="closed.emit()"
      (submitted)="save()"
    >
      @if (!namespace()) {
        <fp-text-field label="Namespace" placeholder="host/owner or host/group/subgroup" [field]="fields.namespace">
          <p hlmFieldDescription>
            You need to own or administer it on the forge.
            @if (fields.namespace().valid()) {
              <span class="block wrap-anywhere"
                >Forge {{ model().namespace.trim().split('/')[0] }} · Owner
                {{ model().namespace.trim().split('/').slice(1).join('/') }}</span
              >
            }
          </p>
        </fp-text-field>
      }
      @if (identities().length > 1) {
        <fp-select label="Join with" [options]="options()" [formField]="fields.identity" />
      } @else if (identities().length) {
        <p class="text-muted-foreground">
          Joining as <span translate="no">{{ identities()[0] }}</span>.
        </p>
      }
      <button actions hlmBtn type="submit" [disabled]="fields().invalid()">
        {{ verb() }}
        @if (identities().includes(model().identity)) {
          as {{ model().identity }}
        }
      </button>
    </fp-dialog>
  `,
})
export class NamespaceForm {
  readonly server = inject(Server);
  readonly namespace = input('');
  readonly verb = input('Enable or join');
  readonly closed = output();
  readonly saved = output<string>();
  readonly model = linkedSignal(() => ({ namespace: this.namespace(), identity: '' }));
  readonly fields = form(this.model, (p) => {
    required(p.namespace, { message: 'Enter a namespace.' });
    pattern(p.namespace, /^\s*[^/\s]+(\/[^/]+)+\s*$/, { message: 'Use host/owner or host/group/subgroup.' });
  });
  // Your identities on the namespace's forge; any that owns it can vouch for it.
  readonly identities = computed(
    () =>
      this.server.me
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
    void this.server.write(
      this.server.api.post('/api/v1/namespaces', {
        body: {
          namespace: namespace.trim(),
          identity: this.identities().includes(identity) ? identity : undefined,
        },
      }),
      {
        changes: namespaceChanges,
        done: (v) => {
          this.saved.emit(v.namespace);
          this.closed.emit();
          return v.result === 'joined'
            ? 'Joined ' + v.namespace + '.'
            : v.result === 'already_member'
              ? 'You are already a member of ' + v.namespace + '.'
              : 'Enabled ' + v.namespace + '.';
        },
        // With a fixed namespace there is no field to point at.
        toFields: (e) =>
          !this.namespace() &&
          applyServerErrors(e, {
            invalid_namespace: this.fields.namespace,
            not_namespace_admin: this.fields.namespace,
          }),
      },
    );
  }
}
