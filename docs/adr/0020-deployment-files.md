# Show deployment files to writers, and only as downloads

Accepted for the [web management](../spec/12-web-management.md), the terminal UI and the CLI.

People want to see what a deployment contains, including a retained one that no site serves any more. The files are already on the server, so browsing them needs no new state. Two questions remain: who may see them, and how to hand out untrusted files from the management origin.

**Write permission.** On a public repository, every account with an identity on that forge has read permission. Read alone would therefore bypass a `password` or `private` [access policy](0011-environment-access.md) and expose files of inactive deployments. Whoever can push already decides what a deployment contains. The viewer doesn't consult the access policy, because the policy governs visitors of a site.

**Always a download.** The API shares its origin with the dashboard. A page or SVG that a browser rendered there could act with the management session. The server sends every file as an `application/octet-stream` attachment with `nosniff` and a sandboxing CSP, whatever its name or content. The dashboard fetches the bytes and shows them as plain text or in an `<img>`, where nothing runs. It never renders HTML.

## Consequences

A writer can read a password-protected environment without its password, and a server admin can read every deployment. A file uploaded by mistake stays visible to them until retention or deletion removes the deployment. The viewer shows files as uploaded: redirects, headers and SPA fallback don't apply. To see a page as visitors do, open the site.

Each page of a list reads the whole folder. That takes about 0.1 seconds for 49 000 files in one folder, so there is no cache or index. Listing all pages of such a folder in the CLI takes about a minute.
