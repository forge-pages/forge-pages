# The CLI posts preview comments from inside CI, not a server-side bot

The preview comment is upserted by `git pages deploy` using the CI job's own forge token: `GITHUB_TOKEN`, Forgejo's job token, or an optional GitLab project access token. The server therefore holds no write credentials for any forge, and needs no bot accounts or GitHub App installation per org. On GitLab, `environment:url` shows the link in the MR widget even when no token is configured.

## Considered Options

- **Server posts via bot account/GitHub App**: simpler workflows, but the server would need write access to every forge and namespace. Revisit if CI-token comments prove limiting.

## Consequences

- Comments appear as authored by the CI identity (e.g. `github-actions[bot]`).
- A missing or under-privileged token degrades to a warning, never a failed deploy.
