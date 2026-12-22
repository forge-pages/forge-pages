import { TestBed } from '@angular/core/testing';
import { Access, consequences, passwordLengthError } from './access';

describe('Access', () => {
  it('checks both Unicode character and byte limits', () => {
    expect(passwordLengthError('🌱'.repeat(7))).toBeTruthy();
    expect(passwordLengthError('🌱'.repeat(64))).toBe('');
    expect(passwordLengthError('🌱'.repeat(65))).toBeTruthy();
  });
  it('generates by default and clears manual password fields', () => {
    const fixture = TestBed.createComponent(Access);
    fixture.componentRef.setInput('label', 'Production');
    const editor = fixture.componentInstance;
    editor.model.update((m) => ({ ...m, mode: 'password' }));
    fixture.detectChanges();
    expect(editor.value()).toEqual({ mode: 'password', generate_password: true });
    const manual = { mode: 'password', rotate: false, generate: false } as const;
    editor.model.set({ ...manual, password: 'abcdefgh', repeat: 'abcdefgx' });
    expect(editor.error()).toMatch(/match/);
    editor.model.set({ ...manual, password: 'abcdefgh', repeat: 'abcdefgh' });
    fixture.detectChanges();
    expect(editor.value()).toEqual({ mode: 'password', password: 'abcdefgh' });
    editor.clearSecrets();
    expect(editor.model()).toEqual({ ...manual, password: '', repeat: '' });
    expect(editor.error()).toBeTruthy();
    editor.clear();
    fixture.detectChanges();
    expect(editor.value()).toBeUndefined();
    expect(fixture.nativeElement.querySelector('input[type=password]')).toBeNull();
  });
  it('sends only access changes and says what they do', () => {
    const fixture = TestBed.createComponent(Access);
    fixture.componentRef.setInput('label', 'Production');
    fixture.componentRef.setInput('current', { configured: 'password', effective: 'password', source: 'project' });
    fixture.detectChanges();
    const editor = fixture.componentInstance;
    expect(editor.value()).toBeUndefined();
    expect(consequences(editor)).toEqual([]);
    editor.model.update((m) => ({ ...m, rotate: true }));
    expect(editor.value()).toEqual({ mode: 'password', generate_password: true });
    expect(consequences(editor)).toEqual(['Production: the current password stops working.']);
    editor.model.update((m) => ({ ...m, mode: 'public' }));
    expect(editor.value()).toEqual({ mode: 'public' });
    expect(consequences(editor, { repoPrivate: true, overrides: 2 })).toEqual([
      'Production: password → public.',
      'The password no longer protects it.',
      'The repository is private: this publishes the built site to anyone.',
      '2 previews with their own access keep it.',
    ]);
    expect(consequences(editor, { repoPrivate: false }).join()).not.toContain('private');
  });
});
