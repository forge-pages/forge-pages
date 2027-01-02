import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Component, EnvironmentInjector, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideIconFiles } from '@shared/icons/loader';
import { Clipboard, Copy } from './clipboard';
import { Listing, Sort } from './list';
import { Secrets, SecretsDialog } from './secrets';

const settled = () => new Promise((done) => setTimeout(done));
const query = signal<ReturnType<Listing['query']>>({});

@Component({
  imports: [Copy, Sort],
  template: `<button fpCopy="a">Copy</button>
    <table>
      <tr>
        <th fpSort="name" [list]="list">Name</th>
      </tr>
    </table>`,
})
class Host {
  readonly list = { query } as unknown as Listing;
}

// NgIcon shows whichever file arrives last, even for a name it no longer has.
describe('icons that change while their files load', () => {
  let http: HttpTestingController;
  beforeEach(() => {
    query.set({});
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting(), provideIconFiles()],
    });
    http = TestBed.inject(HttpTestingController);
    // Without the file that has all of them, as in the development server after an icon was added.
    TestBed.inject(EnvironmentInjector);
    http.expectOne('icons/all.json').flush({});
  });

  async function answer(name: string) {
    await settled(); // for the request to be made
    http.expectOne(`icons/${name}.svg`).flush(`<svg data-icon="${name}"></svg>`);
    await settled();
  }
  const shown = (root: ParentNode, within: string) =>
    [...root.querySelectorAll(`${within} ng-icon svg`)].map((svg) => svg.getAttribute('data-icon'));

  it('keeps the check of a copied value', async () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();
    TestBed.inject(Clipboard).copied.set('a');
    fixture.detectChanges();
    await answer('lucideCheck');
    await answer('lucideCopy');
    expect(shown(fixture.nativeElement, '[fpCopy]')).toEqual(['lucideCheck']);
  });

  it('keeps the direction of a sorted column', async () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();
    query.set({ sort: 'name', order: 'asc' });
    fixture.detectChanges();
    query.set({ sort: 'name', order: 'desc' });
    fixture.detectChanges();
    await answer('lucideArrowDown');
    await answer('lucideArrowUp');
    await answer('lucideChevronsUpDown');
    expect(shown(fixture.nativeElement, 'th')).toEqual(['lucideArrowDown']);
  });

  it('keeps the icon of a revealed secret', async () => {
    const fixture = TestBed.createComponent(SecretsDialog);
    TestBed.inject(Secrets).show([{ label: 'Password', value: 'maple' }]);
    fixture.autoDetectChanges();
    await fixture.whenStable();
    const reveal = [...document.querySelectorAll('button')].find((b) => b.textContent?.includes('Reveal'))!;
    reveal.click();
    await fixture.whenStable();
    await answer('lucideEyeOff');
    await answer('lucideEye');
    expect(reveal.textContent).toContain('Hide');
    expect([...reveal.querySelectorAll('svg')].map((svg) => svg.getAttribute('data-icon'))).toEqual(['lucideEyeOff']);
  });
});

describe('icon files', () => {
  let http: HttpTestingController;
  beforeEach(() => {
    query.set({});
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting(), provideIconFiles()],
    });
    http = TestBed.inject(HttpTestingController);
  });
  const shown = (root: ParentNode) =>
    [...root.querySelectorAll('ng-icon svg')].map((svg) => svg.getAttribute('data-icon'));

  it('shows every icon after one request', async () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();
    const names = ['lucideCopy', 'lucideChevronsUpDown'];
    http
      .expectOne('icons/all.json')
      .flush(Object.fromEntries(names.map((name) => [name, `<svg data-icon="${name}"></svg>`])));
    await settled();
    expect(shown(fixture.nativeElement)).toEqual(names);
    http.verify();
  });

  it('loads icons one by one when that request fails', async () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();
    http.expectOne('icons/all.json').flush('', { status: 404, statusText: 'Not Found' });
    await settled();
    for (const name of ['lucideCopy', 'lucideChevronsUpDown'])
      http.expectOne(`icons/${name}.svg`).flush(`<svg data-icon="${name}"></svg>`);
    await settled();
    expect(shown(fixture.nativeElement)).toHaveLength(2);
  });
});
