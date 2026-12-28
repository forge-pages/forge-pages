# Forge setup

The [management app](../spec/12-web-management.md) uses the existing forge callback. Test management, CLI and viewer sign-in independently, including linking a second management identity. If repository search is incomplete, enter the full repository path. Registration still checks live permissions.

forge-pages talks to each forge in two ways:

- **CI identity tokens** (OIDC) prove which repository and ref a CI job runs for. No setup on the forge, apart from enabling them in the workflow.
- **OAuth** logs humans in (`git pages login`) and checks their permissions live. This needs **one OAuth app per forge**.

The callback URL is always:

```
<public_url>/auth/<forge host>/callback
e.g. https://pages.example.com/auth/github.com/callback
```

Put the client ID and secret into the server config (`forges[].oauth`), typically via `.env`. The server only ever **reads** from the forge with these tokens; it stores them encrypted.

## GitHub (github.com and GHES)

1. _Settings → Developer settings → OAuth Apps → New OAuth App_ (for an org: _Org settings → Developer settings_).
2. Homepage URL: your `public_url`. Callback URL: `https://pages.example.com/auth/github.com/callback`.
3. **Enable Device Flow** (checkbox on the app page). `git pages login` then uses the device flow; without it, it falls back to browser login.
4. Generate a client secret.

The GitHub client requests `read:org` and `repo` by default for both management and viewer OAuth. The `repo` scope includes write privileges even though forge-pages uses it only for reads. Review the consent screen before enabling viewer sign-in. If you override `forges[].oauth.scopes`, verify access to private repositories with the resulting token.

```yaml
forges:
  - host: github.com
    type: github
    oauth: { client_id: Ov23li…, client_secret: ${GITHUB_CLIENT_SECRET} }
```

**GHES**: use your host (`host: github.company.com`). The OIDC issuer defaults to `https://<host>/_services/token`, the API to `https://<host>/api/v3`.

## GitLab (gitlab.com and self-managed)

1. _User settings → Applications_ (or a group's _Settings → Applications_, or instance-wide in the Admin area).
2. Redirect URI: `https://pages.example.com/auth/gitlab.com/callback` (use your instance host).
3. Confidential: yes. Scopes: **`read_user`** and **`read_api`**.

Device flow is used automatically on GitLab ≥ 17.1. The OIDC issuer is the instance URL (`https://gitlab.com`); jobs declare their token with `id_tokens:`.

```yaml
forges:
  - host: gitlab.company.com
    type: gitlab
    oauth: { client_id: …, client_secret: ${GITLAB_CLIENT_SECRET} }
```

## Forgejo (incl. Codeberg) and Gitea

1. _Settings → Applications → Manage OAuth2 applications_.
2. Redirect URI: `https://pages.example.com/auth/codeberg.org/callback`. Confidential client.
3. Forgejo/Gitea OAuth tokens are scoped by the token request; forge-pages asks for `read:user read:organization read:repository`.

Forgejo/Gitea have no device flow, so `git pages login` opens a browser.

**CI identity tokens** require **Forgejo ≥ 15** (`enable-openid-connect: true` on the job, forgejo-runner ≥ 12.5). Forgejo 15 tokens carry no repository IDs, so the server resolves the repository by path: public repositories work, private ones need a project token with `preview:deploy` or `production:deploy`. The issuer defaults to `https://<host>/api/actions`. Gitea only issues GitHub-format tokens on recent versions; for older instances set `oidc: false` and use project tokens:

```yaml
forges:
  - host: codeberg.org
    type: forgejo
    oauth: { client_id: …, client_secret: ${CODEBERG_CLIENT_SECRET} }
  - host: git.old-company.com
    type: gitea
    oidc: false        # project tokens only
    oauth: { client_id: …, client_secret: ${GITEA_CLIENT_SECRET} }
```

## Links to the forge

The dashboard, terminal UI and CLI link repositories, commits, branches, pull requests, CI runs and users to the forge's `url`. Set it to the address people open in their browser, not to one that only the server can reach. Links need no access to the forge and no extra OAuth scope. Whoever follows one needs access there.

Deployments made with a CI identity token also link to their run, workflow and the person who triggered it. Everyone who can read the repository sees that name.

## Overrides

| Key           | Default          | Use for                                                                                            |
| ------------- | ---------------- | -------------------------------------------------------------------------------------------------- |
| `url`         | `https://<host>` | Instances on another scheme/port/path, as browsers open them (e.g. `http://localhost:3000` in dev) |
| `api_url`     | per type         | Unusual API paths                                                                                  |
| `oidc_issuer` | per type         | Non-default issuers                                                                                |
| `oidc: false` | `true`           | Forges that can't issue CI identity tokens                                                         |

## Viewer sign-in (unreleased)

[Private sites](protection.md) reuse the configured forge application and browser callback, including on instances using device login for the CLI. Configure the existing `/auth/{forge}/callback` on the public server origin. Site hosts and custom domains need no separate OAuth registration. Verify explicit read access with a read-only collaborator as well as an unrelated identity before rollout.

For each configured forge, verify a repository owner, a direct read-only collaborator, an inherited team reader, a writer and an admin can enter. Test unrelated users on public and internal repositories. Remove an existing reader’s grant and repeat after 60 seconds. Keep the site private if a check fails and investigate forge permissions.

- GitHub organization base permissions alone may be insufficient to establish explicit access. Use a direct grant or a team with repository access.
- GitLab requires at least Reporter access for the membership check.
- Forgejo and Gitea teams must grant access to repository code. A team limited to issues does not qualify.
