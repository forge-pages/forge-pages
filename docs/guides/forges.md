# Forge setup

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

Scopes requested: `read:user`, `read:org` (org owner check for `namespace enable`). Repository permissions are read through the API with the user's token. Private repositories additionally need `repo`, which GitHub OAuth apps can't grant read-only; without it, only public repos can be managed by non-admin accounts.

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

**CI identity tokens** require **Forgejo ≥ 15** (`enable-openid-connect: true` on the job, forgejo-runner ≥ 12.5). Forgejo 15 tokens carry no repository IDs, so the server resolves the repository by path: public repositories work, private ones need a deploy token. The issuer defaults to `https://<host>/api/actions`. Gitea only issues GitHub-format tokens on recent versions; for older instances set `oidc: false` and use deploy tokens:

```yaml
forges:
  - host: codeberg.org
    type: forgejo
    oauth: { client_id: …, client_secret: ${CODEBERG_CLIENT_SECRET} }
  - host: git.old-company.com
    type: gitea
    oidc: false        # deploy tokens only
    oauth: { client_id: …, client_secret: ${GITEA_CLIENT_SECRET} }
```

## Overrides

| Key           | Default          | Use for                                                                |
| ------------- | ---------------- | ---------------------------------------------------------------------- |
| `url`         | `https://<host>` | Instances on another scheme/port (e.g. `http://localhost:3000` in dev) |
| `api_url`     | per type         | Unusual API paths                                                      |
| `oidc_issuer` | per type         | Non-default issuers                                                    |
| `oidc: false` | `true`           | Forges that can't issue CI identity tokens                             |

## Planned viewer sign-in

[Private sites](protection.md) reuse the configured forge application and browser callback, including on instances using device login for the CLI. Configure the existing `/auth/{forge}/callback` on the public server origin. Site hosts and custom domains need no separate OAuth registration. Verify explicit read access with a read-only collaborator as well as an unrelated identity before rollout.
