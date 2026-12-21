# The first management login on an empty server becomes admin

On a server with no accounts, the first successful dashboard or CLI management login creates the admin account. Later accounts require an invite. Viewer sign-in never participates in bootstrap or creates an account. This was chosen deliberately over a setup code printed in the logs, or admin identities in the config, because it's the simplest possible bootstrap.

## Consequences

- Anyone who reaches a fresh, unclaimed server first can claim it. The server logs a prominent "unclaimed" warning until an account exists, and the docs tell operators to log in before exposing the server publicly.
- There are no server-local admin commands: all administration goes through the API from the dashboard, CLI or TUI. If every admin loses access to their forge account, the only way back is editing the SQLite database by hand. `git pages doctor` therefore warns when a server has only one admin.
- If this proves risky in practice, a setup code or a config-pinned admin can be added without changing the account model.
