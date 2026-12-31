# Protecting production and previews

> **Unreleased.** This guide describes the protection release. Until your server and CLI run it, deployed content is public, including content built from private repositories.

Production and previews of every project are protected independently. Reference: [protection spec](../spec/11-protection.md).

| Mode       | Who can view                                                                                                                   |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------ |
| `public`   | Anyone                                                                                                                         |
| `private`  | A visitor who signs in on the repository's own forge with an account that has explicit read access (owner, collaborator, team) |
| `password` | Anyone who knows the shared password                                                                                           |

A [project token](#test-a-protected-preview) with a read scope also lets automation fetch protected content. Visitors never need a forge-pages account or invite, and signing in to view a site never grants management rights.

Each environment either has its own mode or inherits one:

| Target     | First configured value wins                                   |
| ---------- | ------------------------------------------------------------- |
| Production | project production access → server default                    |
| Preview    | the PR's own access → project preview access → server default |

Both server defaults start at `public`, so nothing changes on upgrade. `inherit` removes a setting so the environment follows its parent again. Changing the visibility of the repository never changes access. `git pages project show` warns when a private repository has a public environment.

## Who can change access

| Action                                                                      | Permission on the repository |
| --------------------------------------------------------------------------- | ---------------------------- |
| See modes, inheritance and warnings                                         | read                         |
| Set, rotate or reset one PR's access (including making it public)           | write                        |
| Browse and download the files of any deployment, protected or not           | write                        |
| Set production or the preview access, rotate their passwords, manage tokens | admin                        |

Only people signed in to the dashboard, CLI or TUI can change access. CI identity tokens, project tokens, redeploys and rollbacks never change it.

## Publish documentation with private previews

As a repository admin, set access before the first upload so the first deployment is protected from its first byte:

```sh
git pages project create github.com/acme/docs --production-access public --preview-access private
```

For an existing project named `docs`:

```sh
git pages project set docs --production-access public --preview-access private
git pages project show docs
```

Open a preview in a fresh browser session. forge-pages sends you to its sign-in page; choose **Continue with GitHub** and sign in with a collaborator account. Check that an unrelated account is denied, even for an open-source repository: public visibility alone never grants access. Production stays public on all its hostnames, including custom domains.

Access is checked against the forge on every sign-in and at most 60 seconds after a previous check, so removing someone from the repository takes effect within a minute. If the forge can't be reached, visitors get a "try again" page instead of stale access.

## Share one preview

A writer can share PR 42 with an external reviewer:

```sh
git pages preview set docs 42 --access password --generate-password
```

The server generates three random words, such as `maple-orbit-sunny`, and shows them once. Send the passphrase privately; anyone who knows it can view this preview. Never paste it into a PR comment. Three-word passphrases resist casual guessing, not determined attacks: password attempts are throttled per IP, but prefer `private` for sensitive content.

Other ways to set a password:

```sh
git pages preview set docs 42 --access password                       # prompts twice, without echo
printf '%s' "$REVIEW_PASSWORD" | git pages preview set docs 42 --access password --password-stdin
```

Passwords need at least 8 characters. Passwords are never accepted as command-line arguments. Repeat the command to rotate the password: viewers who used the old one must enter the new one. Previews inheriting the same password share a sign-in. An individual override has independent sessions even if the password text matches. Rotating the shared password signs out all inheriting previews. A preview password set this way also works before PR 42 deploys; such a pending setting expires with the preview TTL if the PR never deploys.

To return to the project's preview access:

```sh
git pages preview set docs 42 --access inherit
```

Deploying again keeps a PR's own access. Deleting the preview or its expiry removes it, together with its sessions and tokens bound to it; a reopened PR starts by inheriting again.

`git pages project access docs` lists production, the preview access and every PR with its own access, including pending ones. In the TUI (`git pages tui`), open the project: on **Overview** press `a` for production access and `v` for the preview access; on **Previews** press `a` for the selected preview or `A` for any PR number. An empty password in the TUI generates one.

## Signing out

Visitors sign out at `/.forge-pages/logout` on any protected site, for example `https://pr-42.docs.pages.example.com/.forge-pages/logout`. They can sign out of that site, which also lets them pick a different forge account next time, or end every viewer session of the browser. Sessions last seven days by default.

## Test a protected preview

Have an admin create a short-lived token limited to reading one PR and store it in the test job's secret store:

```sh
git pages token create github.com/acme/docs --scope preview:read --preview 42 --expires 7d
```

| Scope               | Allows                     |
| ------------------- | -------------------------- |
| `preview:read`      | Fetch protected previews   |
| `preview:deploy`    | Deploy and delete previews |
| `production:read`   | Fetch protected production |
| `production:deploy` | Deploy production          |

Repeat `--scope` to combine scopes. Without `--scope`, a token gets `preview:deploy` only. `--preview <n>` limits every preview operation to that PR and can't be combined with production scopes. Scopes never change: create a new token and revoke the old one instead.

Use the final serving URL and send the token only to that host:

```sh
curl --fail -H "Authorization: Bearer $FORGE_PAGES_TOKEN" https://pr-42.docs.pages.example.com/
```

| Status | Meaning                                                                                          |
| ------ | ------------------------------------------------------------------------------------------------ |
| 401    | Credentials are missing, invalid, expired or revoked (an invalid token fails even with a cookie) |
| 403    | Valid credentials without access: check the scope, the PR number and the repository              |
| 429    | Too many password attempts; wait for `Retry-After`                                               |
| 503    | The forge couldn't verify access; retry later                                                    |

Browsers navigating to a protected page are redirected to sign in. Other requests without credentials, such as assets, `curl` or `fetch`, get 401. Password changes don't affect tokens. A token's creator needs a usable forge login for private repositories. After a repository transfer, create new tokens under the new owner.

Deployments and preview deletions check ownership live. Site reads reuse a successful check for up to 60 seconds, so reads may continue briefly after a transfer or loss of the creator's private repository access. To stop access immediately, run `git pages token revoke <id>`.

## CI and preview comments

Deploys report the effective access. The GitHub/Forgejo action sets the `access` output, GitLab jobs get `FORGE_PAGES_ACCESS`, and the preview comment and job summary say whether a preview is private or password protected. URLs, comments and logs never contain passwords, tokens or sign-in codes. See [CI setup](ci.md#project-tokens).

## Before changing a public site

Protection takes effect immediately for all hostnames, but it can't recall what was public before:

- Previously downloaded files and responses cached by browsers, proxies or search engines stay where they are.
- An installed service worker can keep serving cached pages until the browser updates it. Ship a service worker that unregisters itself before protecting such a site.
- Remove exposed secrets at their source and rotate them.

Check every hostname and an asset URL from a fresh browser session after the change. Protected responses are sent with `Cache-Control: private, no-store` and `X-Robots-Tag: noindex, nofollow, noarchive`, which `headers:` in `forge-pages.yml` can't override.
