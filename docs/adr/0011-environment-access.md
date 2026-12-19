# Enforce access on the server for each environment

Accepted for the [protection release](../spec/11-protection.md).

PR authors control deployed files and repo configuration. A rollback can also restore old files. Either path could undo a restriction stored in the upload. Store live policy separately and resolve inheritance on every request. Use the same production policy on every hostname. Operators supply defaults, project admins set production and preview defaults, and writers can publish individual previews publicly.

## Consequences

- Restricting content takes effect without a deployment. Existing public copies cannot be recalled.
- An inherited policy has one password and one revocation boundary. A per-PR override isolates that PR until deletion or expiry.
- A writer can disclose preview content. Operators who need a mandatory minimum cannot enforce one through these defaults.
- Central login keeps passwords and forge credentials off untrusted sites. Host-bound redemption supports custom domains without cross-domain cookies. The server verifies grants even when the Angular client is bypassed.
