# Accept cookies and bearer credentials on the same management API

Accepted for the [management release](../spec/08-security.md).

A persistent bearer token in browser storage would expose a reusable credential to scripts. A second browser API would duplicate routing and complicate client generation. Accept a host-only HttpOnly session cookie on the existing human endpoints. Keep CLI bearer authentication and the same session table, expiry policy, logout and authorization checks. Each login creates a distinct revocable session.

## Consequences

- Explicit Authorization wins even when invalid. A cookie never grants machine credentials. Viewer credentials cannot authorize management.
- Hosted sites can be same-site siblings. Require exact-origin and session-bound CSRF checks on browser mutations. Bind OAuth state to a single browser, forge, flow and intent.
- Enabling the dashboard changes the cookie boundary. Turning it off disables management cookies and browser login without breaking viewer or CLI OAuth.
- Admins can revoke another account’s sessions together. Only the account holder sees individual sessions.
