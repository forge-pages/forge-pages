import { Component, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { HttpErrorResponse } from '@angular/common/http';
import { form, required } from '@angular/forms/signals';
import { applyServerErrors, branchName } from './forms';
import { TextField } from './text-field';

@Component({
  imports: [TextField],
  template: `<fp-text-field label="Name" [field]="fields.name" /><fp-text-field
      label="Other"
      [field]="fields.other"
    />`,
})
class Named {
  readonly model = signal({ name: 'taken', other: '' });
  readonly fields = form(this.model, (p) => required(p.name, { message: 'Enter a name.' }));
}

describe('Forms', () => {
  it('rejects a branch of only spaces', () => {
    TestBed.runInInjectionContext(() => {
      const model = signal({ branch: '  ' });
      const fields = form(model, (p) => branchName(p.branch));
      expect(fields().invalid()).toBe(true);
      model.set({ branch: 'main' });
      expect(fields().invalid()).toBe(false);
    });
  });
  it('shows server validation errors at the field until it changes', async () => {
    const fixture = TestBed.createComponent(Named);
    const { fields } = fixture.componentInstance;
    await fixture.whenStable();
    const [input] = fixture.nativeElement.querySelectorAll('input') as HTMLInputElement[];
    const conflict = (code: string) =>
      new HttpErrorResponse({ status: 409, error: { error: { code, message: 'Name taken.', hint: 'Pick another.' } } });
    expect(applyServerErrors(conflict('project_exists'), { name_taken: fields.name })).toBe(false);
    expect(applyServerErrors(Error('offline'), { name_taken: fields.name })).toBe(false);
    expect(applyServerErrors(conflict('name_taken'), { name_taken: fields.name })).toBe(true);
    await fixture.whenStable();
    expect(input.getAttribute('aria-invalid')).toBe('true');
    const error = fixture.nativeElement.querySelector('#' + input.getAttribute('aria-describedby'));
    expect(error?.textContent.trim()).toBe('Name taken. Pick another.');
    fields.name().value.set('free');
    await fixture.whenStable();
    expect(input.hasAttribute('aria-invalid')).toBe(false);
    expect(input.hasAttribute('aria-describedby')).toBe(false);
    // Submitting marked the field touched, so client validators now show at once.
    fields.name().value.set('');
    await fixture.whenStable();
    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(fixture.nativeElement.querySelector('[data-slot=field-error]').textContent.trim()).toBe('Enter a name.');
  });
});
