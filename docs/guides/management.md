# Manage a forge-pages server

Open the server’s public URL. Use the same forge account that owns or administers the repository. On an empty server the first successful management login becomes admin. [Claim the instance privately](operator.md#dashboard-upgrade) before inviting others. Visiting a protected site signs you into that site separately.

## Join and register a project

1. Ask an admin for a single-use invite link or CLI command. Complete sign-in on the intended forge. If you already have an account, link additional identities from Account instead of redeeming another invite.
2. Open Projects. Start registration and search for the repository or enter its full path, such as `github.com/acme/docs`. In `git pages tui` press `n` on Projects. To use the CLI directly run `git pages project create github.com/acme/docs`.
3. Check the namespace. Enabling an organization or group lets its eligible repositories deploy. Only an owner or administrator of that namespace on the forge can enable it.
4. Check the production branch, name and [access policies](protection.md). The default branch for production is `main`. Check the effective access before publishing a private repository. Save any generated passwords when they appear.
5. Connect [your CI workflow](ci.md). Registration reserves a name. The first successful CI upload supplies the site files. Manage [custom domains](custom-domains.md) through repository configuration.

## Operate a site

Use Deployments to inspect the commit, ref and file counts. Open a deployment to see its CI run, workflow and who triggered it. These come from the CI identity token, so deployments made with a project token don't have them. Check the target deployment before rolling back production. Review [preview access](protection.md) separately, especially when another person can write to the repository. For automation, issue only the needed token scopes. When replacing a token, update the pipeline and test it before revoking the old token.

In the dashboard, an arrow icon marks links that open the forge: repositories, commits, branches, pull requests, CI runs, workflows and users. In `git pages tui`, press `o` to open the selected row's main link and `g` to choose from all of them. Over SSH, where no browser opens, copy the URL from the dialog.

Disabling a namespace stops new deployments and keeps existing sites available. Deleting its projects also removes site content. Check nested groups and affected projects first with `git pages namespace impact <host>/<path>`. List members and their verification state with `git pages namespace member list <host>/<path>`.

### Browse the files of a deployment

With write permission on the repository you can look into every deployment the server still has, also those that no site serves any more:

- In the dashboard, open a deployment and choose **Browse files**. Text and images show a preview. HTML is shown as source.
- In `git pages tui`, open a deployment and switch to **Files**. Press `enter` to open a folder and `d` to download a file.
- On the command line, use `git pages deployment files docs 12 assets` and `git pages deployment download docs 12 assets/app.js`.

You see the files as they were uploaded. Access policies apply to visitors, not here, so writers and server admins can read a protected site's files without its password. If someone uploads a secret by mistake, replace the secret. Deploying again doesn't remove it from earlier deployments.

What happens to the previous files when you deploy again depends on the environment:

| Environment | Earlier deployments                                                                                                                                                   |
| ----------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Production  | The server keeps the newest three, always including the active one, for browsing and rollback. The operator can change the number with `production.keep_deployments`. |
| Preview     | Only the latest deployment stays. It is deleted 14 days after the last deploy by default (`previews.ttl`), or when someone or your CI deletes the preview.            |

## Sessions and account recovery

Review active logins under Account or run `git pages session list`. Each login is named after the client that last used it, such as `Chrome 143 on desktop` or `forge-pages CLI v0.6.0`. The name comes from the client's `User-Agent`, so use it as a hint, not as proof. Revoke a lost device with `git pages session revoke <id>`. Use `git pages session revoke-others` to keep only the current login. Tabs in the same browser profile share a session. The TUI uses the CLI session.

Admins can use `git pages user revoke-sessions <id>` to sign another account out everywhere. Removing the account also revokes its project tokens and may disable personal namespaces or leave an organization without members. Preview this with `git pages user impact <id>` and arrange replacement credentials first.

## Upgrade automation

Upgrade the CLI and server together. Existing scripts using `git pages project list --json` can continue to request the full list. To fetch a specific page, use `--page 2 --page-size 25`. HTTP clients must read `items` from each response and continue until the requested range reaches `total`. See the [API pagination example](../spec/13-api-contract.md#132-lists).
