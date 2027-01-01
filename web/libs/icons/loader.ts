import { HttpBackend, HttpClient } from '@angular/common/http';
import { inject } from '@angular/core';
import { provideNgIconLoader, provideNgIconsConfig, withCaching, withContentSecurityPolicy } from '@ng-icons/core';
import { catchError, of } from 'rxjs';

// Loads the icons ng-icons-manager copied, relative to the application's base URL. Requests skip the interceptors,
// which are for the API.
export function provideIconFiles() {
  return [
    provideNgIconsConfig({}, withContentSecurityPolicy()),
    provideNgIconLoader(
      (name) =>
        new HttpClient(inject(HttpBackend)).get(`icons/${name}.svg`, { responseType: 'text' }).pipe(
          // null, which the types leave out, makes NgIcon warn and ask again next time. An error would stay cached.
          catchError(() => of(null as unknown as string)),
        ),
      withCaching(),
    ),
  ];
}
