# 12. Web management

[ADR-0013](../adr/0013-management-dashboard.md) gives the product boundary. A person can claim an instance, join, manage projects and administer the server from a browser. The dashboard and TUI are first-class clients of the [same management API](13-api-contract.md). Keep management capabilities aligned as they evolve. The CLI and CI still handle uploads, builds in CI and integration workflows.

## 12.1 Entry and authentication

Serve management on `public_url`. Reserve health, API, asset, OAuth and viewer routes before matching an explicit management route. Unknown paths return 404. Deep links survive reload and login. The root opens Projects for signed-in accounts and Login otherwise. Login, Help and About show forge-pages, the version, what the server hosts and a copyable `git pages login --server <public_url>` command.

When `web.enabled` is false, serve the plain-text root, disable management assets, routes, browser login and management cookie authentication. Omit browser invite links. Existing invite codes still work through the CLI. Keep viewer protection, CLI OAuth callbacks and bearer access operational. The completed release defaults to enabled. Keep incomplete development builds disabled by default.

- On an unclaimed instance explain that the first successful management login becomes admin. Resolve simultaneous attempts atomically. Show the available login forges and explain missing provider configuration.
- Use [browser OAuth](08-security.md) with the existing forge app and callback. Complete in the browser without CLI code entry. Resume only a validated local destination. Offer retry after cancellation, expiry or denial, and return to the same destination. Pass failures to the page as an error code only and explain it there, so a link can't put its own text on the page. Keep login and identity linking explicit and separate.
- For `/login#invite=<code>` consume the fragment into temporary memory and replace browser history immediately, before waiting for any request. Bind it to the login transaction before leaving for the forge. Accept manual entry. Explain invalid, expired or redeemed invites without exposing account details.
- Use contextual empty states. Offer registration, identity linking and namespace enablement. Guide the first admin to invites and operator documentation. No onboarding wizard. When a session ends, clear private data and return to login without replaying writes.

## 12.2 Navigation and visual design

Use a collapsible desktop sidebar and mobile drawer with Projects, Namespaces, admin-only Accounts, Invites and TLS, Help and the account menu. Show breadcrumbs and a keyboard-accessible command palette (`Cmd+K` or `Ctrl+K`) for project switching, namespace and page navigation and authorized actions. Palette actions use the same confirmations. The account menu exposes profile, identities, sessions, appearance and logout.

| Route                                                               | Purpose                                                                   |
| ------------------------------------------------------------------- | ------------------------------------------------------------------------- |
| `/projects`                                                         | Default searchable project list                                           |
| `/projects/register/new`                                            | Registration, separate from project names                                 |
| `/projects/:project`                                                | Overview with production and repository links                             |
| `/projects/:project/{deployments,previews,domains,tokens,settings}` | Project sections with horizontal navigation and a compact mobile selector |
| `/projects/:project/deployments/:id`                                | Deployment detail                                                         |
| `/namespaces` and `/namespaces/:forge/:path…`                       | List and detail, including nested groups                                  |
| `/account`, `/account/identities`, `/account/sessions`              | Personal account                                                          |
| `/admin/accounts`, `/admin/invites`, `/admin/tls`                   | Administration, with certificate details by hostname                      |

Follow [ADR-0017](../adr/0017-frontend-architecture.md). Use compact tables, stacked rows on mobile, fine borders, clear section spacing, minimal shadows and motion, system typography and monospace technical values. Preserve the original cube artwork. Use orange from the logo (approximately `#fc5d34`) with neutral surfaces and contrast-tested foregrounds. Exclude purple from UI tokens. Pair semantic colors with icons and text. Keep one primary action per page, in its header or list toolbar. Open short forms such as a new token, invite, preview access or account name in a dialog. Enter submits them. Sort lists from their column headers and hide secondary columns on narrow screens. Build with Spartan NG Lyra components and adapt [SimUI](https://simui.dev/) compositions using those components. Support every operation on mobile.

Use English and [glossary](../../GLOSSARY.md) terminology. Target WCAG 2.2 AA with complete keyboard operation, visible focus, restored focus after dialogs, labels, announced status and errors, reduced motion and accessible contrast in both themes. Persist the management system/light/dark choice locally through `dfx-theme`. Default to system. Viewer follows the system without a toggle.

## 12.3 Registration and projects

List the project name, forge/repository, active production or no deployment, effective access, preview count, update time and actionable warnings. Link the name to the overview and provide a separate open-site action. Search and sort on the server. Filter by forge, namespace and access. Search while typing. Preserve page, page size, filters and sort in the URL. Every paginated list links to the first, previous, nearby, next and last pages and offers 10, 25, 50 or 100 rows per page. No separate statistics dashboard.

In the dashboard and TUI, search repositories across linked identities or enter `<host>/<owner>/<repo>`. Offer forge, namespace and eligible-only filters. Show available repositories and safe reasons for ineligibility, including visible existing projects, missing administration rights or disabled namespaces. For an eligible owner offer inline enablement with a separate confirmation explaining deployment rights for the namespace. Preserve form state. Never reveal hidden projects.

Submit the repository, optional name, production branch (default `main`), production and preview policies. Suggest the repository name and then repository-owner on collision. Preview the expected hostname where predictable. Treat the server response as authoritative. Recheck live permissions, namespace state and conflicts. Keep empty projects usable. Provide forge-specific CI snippets, configuration examples and [setup guidance](../guides/ci.md) after registration. Registration uploads nothing.

| Section     | Required behavior                                                                                                                                                                                                                                  |
| ----------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Overview    | Show production URL, repository, active deployment, commit, branch, creator, time, effective access and source, recent deployments, active previews and links to settings. Surface DNS, TLS and namespace problems. Never infer CI build outcomes. |
| Deployments | Show environment, active state, commit and ref when available, creator, time, file count and bytes. Link to detail. Compare current and target production deployments before rollback.                                                             |
| Previews    | List active previews and pending overrides, PR/MR number, site link when available, expiry and effective access. Allow setting an override before deployment and resetting inheritance. Explain cleanup on deletion or expiry.                     |
| Domains     | Keep configuration in the repository. Explain how to edit it. Show primary status, copyable DNS records, verification, recheck, TLS details and, once DNS is verified, authorized retry.                                                           |
| Tokens      | Show description, expiry, grants and PR binding. Support creation, replacement and revocation.                                                                                                                                                     |
| Settings    | Read-only repository and name, editable production branch, access policies and a separate danger zone for project deletion.                                                                                                                        |

## 12.4 Protection and sensitive actions

Use one editor for production, preview defaults and individual PRs. Show configured mode, effective mode and source independently. Inherit follows the parent. Name the access it currently resolves to. Public allows anyone, private requires explicit repository read access, password requires the shared password. Respect [policy permissions and retention](11-protection.md). Show pending expiry. Confirm public exposure of private repositories, at registration also when it comes from a server default, removal of password protection, broader inherited access and changes affecting existing previews. Name the old and new access of each affected environment and the number of exempt overrides.

Default to server generation. Allow manual passwords twice with inline validation against server limits. Offer explicit rotation without reading an existing password. Explain viewer session invalidation and continued token read access. Token creation has separate production and preview read/deploy checkboxes. Default only to `preview:deploy` and explain deletion rights. Include description, expiry and optional PR restriction, which excludes production. Replacement copies settings, including the exact lifetime, into a new form. Revoke the original only on explicit request after migration.

Show new tokens, invite credentials and generated passwords once in a masked dialog with individual reveal/copy controls and explicit acknowledgement before dismissal. Label both passwords when generated together. Include the CLI invite command and, when enabled, the browser link. Keep secrets in temporary dialog memory only. Exclude them from retained query and mutation data, developer tools, logs, persistent storage and URLs except the intentional invite fragment. Clear on close, logout and account change. If a response is lost, explain recovery by rotation or replacement. Never automatically repeat a secret-issuing request.

Hide unauthorized navigation and permanently unavailable actions. Disable temporarily unavailable actions with an explanation. Handle permission changes on submission and refresh capabilities. Confirm preview deletion and token revocation with a dialog. Require typing the project, namespace or account name for project deletion, cascading namespace deletion or account removal. Identify accounts by stable ID and linked identities as names may repeat.

## 12.5 Namespaces and administration

- Namespace detail includes overview, projects and members. Show disabled, orphaned, unverified and no-longer-owner states distinctly. Membership vouches for ownership and grants no project rights. Preselect a sole eligible identity or choose by host and username. Support enable, join, leave and admin member removal. Offer Join or Leave from the namespace's `member` field. Explain [personal and last-member effects](02-accounts-and-permissions.md).
- Ordinary disabling blocks deployments while existing sites keep serving. Separate cascading deletion into a danger zone. Preview affected projects including nested GitLab groups, respect visibility and report partial results accurately. Refresh after an error before offering further action.
- Show profile name, role and account information. Only admins rename. Link identities through OAuth. Explain personal namespace and membership effects before unlinking. Protect the last identity. Show why linking failed on Identities. Show current session, client label, creation, last use and expiry. Allow individual revocation and signing out everywhere else.
- Admins can promote, demote, rename, revoke all sessions and remove accounts. Show removal impact including token revocation, disabled personal namespaces and orphaned groups. Protect the last admin and warn when only one remains.
- Invites default to member. Admin requires explicit selection. Show expiry, status, creator and redemption information, with revoke for outstanding invites. Never redisplay an existing code.
- Hide TLS administration without managed certificates. Search inventory and inspect hostname, state, expiry, renewal and provisioning errors, next attempt and associated resource where known. Allow admin retry. Use safe diagnostics only. Keep server configuration, forge credentials and infrastructure outside management.
- Show warnings near the affected resources with recovery actions. No notification center.

## 12.6 Engineering and verification

One Angular 22 CLI workspace under `web/` contains `projects/management`, `projects/viewer` and `libs/{api,ui,branding,theme}`. Use standalone components, Tailwind, separate entry points and no Nx or SSR. Lazy-load project, namespace, account and administration routes. Co-locate feature components, queries and mutations. Keep API setup, authentication and shell in core. Share reusable components only.

Use `dfx-openapi` with Angular HttpClient and separate interceptors per application. TanStack Query Angular owns remote state, errors and invalidation. Scope keys by account, resource and normalized list parameters. Clear on session changes. Use signals for temporary state and Angular Signal Forms for editing and server validation. Keep pending actions disabled, wait for confirmation from the server and invalidate affected queries. Refetch on focus, allow manual refresh and poll only while waiting for DNS, TLS or a first deployment. Pause hidden tabs and stop on completion. While the server is unreachable keep loaded data and unsaved edits next to the error. After a refusal remove them. Disable destructive confirmations whose impact can't be refreshed. The browser's Back closes a dialog, except one with a running request or unsaved credentials. No persistent data cache or additional entity store.

Run Vitest for components and query behavior. Use [Playwright](../adr/0018-browser-testing.md) for all browser testing with embedded assets, fakeforge, desktop and mobile, keyboard and axe checks. Keep light/dark screenshots of login, projects, overview, settings, complex dialogs and administration. Keep real Forgejo integration coverage. Verify management-disabled operation and viewer independence in release builds.
