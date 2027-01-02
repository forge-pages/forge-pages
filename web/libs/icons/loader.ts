import { HttpBackend, HttpClient } from '@angular/common/http';
import { inject, Injectable, provideEnvironmentInitializer } from '@angular/core';
import { provideNgIconLoader, provideNgIconsConfig, withCaching, withContentSecurityPolicy } from '@ng-icons/core';
import { firstValueFrom } from 'rxjs';

// Reads the icons ng-icons-manager copied, relative to the application's base URL. Requests skip the interceptors,
// which are for the API.
@Injectable({ providedIn: 'root' })
class IconFiles {
  private readonly http = new HttpClient(inject(HttpBackend));
  // check-icons.mjs writes every icon to one file, so that a page doesn't wait for a request per icon.
  private readonly all = firstValueFrom(this.http.get<Record<string, string>>('icons/all.json')).catch(
    (): Record<string, string> => ({}),
  );
  async get(name: string) {
    // The file lacks icons that were added while the development server runs.
    return (
      (await this.all)[name] ??
      firstValueFrom(this.http.get(`icons/${name}.svg`, { responseType: 'text' })).catch(
        // null, which the types leave out, makes NgIcon warn and ask again next time. An error would stay cached.
        () => null as unknown as string,
      )
    );
  }
}

export function provideIconFiles() {
  return [
    provideNgIconsConfig({}, withContentSecurityPolicy()),
    provideNgIconLoader((name) => inject(IconFiles).get(name), withCaching()),
    // Starts with the application instead of with its first icon.
    provideEnvironmentInitializer(() => void inject(IconFiles)),
  ];
}
