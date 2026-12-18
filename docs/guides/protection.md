# Protecting production and previews

**Planned release.** These examples describe the [agreed design](../spec/11-protection.md). Current deployments are public, including those built from private repositories. Keep sensitive content out of uploads until protection is available and verified.

## Publish documentation with private previews

As a repository admin, set access before the first upload. For an existing project named `docs`, run the following commands when the feature ships.

```sh
git pages project set docs --production-access public
git pages project set docs --preview-access private
```

Open a preview in a fresh browser session. Choose the repository's forge and sign in with a collaborator account. No forge-pages invite is needed. Verify an unrelated account is denied, even for an open-source repository. Production stays public across all domains.

## Share one preview

A writer can share PR 42 with an external reviewer.

```sh
git pages preview set docs 42 --access password --generate-password
```

Send the three-word passphrase privately. Anyone who knows it can view this preview. Never paste it into a PR comment. Repeat the command to rotate it and end existing password sessions. Omit the generation flag to enter and confirm your own password. Use `--password-stdin` for secret input from automation under an authorized management session.

```sh
git pages preview set docs 42 --access inherit
```

This discards the override and restores the current preview default. A deployment alone leaves the override intact. Use `/.forge-pages/logout` to sign out of a policy or all viewer sessions.

## Test a protected preview

Have an admin create a short-lived credential and store the result in the test job's secret store.

```sh
git pages token create github.com/acme/docs --scope preview:read --preview 42 --expires 7d
```

Use the final serving URL. Send the credential only to that host.

```sh
curl --fail -H "Authorization: Bearer $FORGE_PAGES_TOKEN" https://pr-42.docs.pages.example.com/
```

A 401 means credentials are missing or invalid. For 403 check the selected identity, repository grant, scope and PR number. For 429 wait until the indicated retry time. If verification returns 503, check forge availability. Password changes do not revoke tokens. Use `git pages token revoke <id>` to end token access.

## Before changing a public site

Check every hostname and an asset URL from a fresh session. Previously downloaded files, caches and service workers can retain public content. Remove exposed secrets at their source and rotate them.
