# forge-pages

forge-pages hosts static sites built by a forge's CI. It serves a production site and per-pull-request previews for each repository.

## People and access

**Operator**:
The person who runs a forge-pages server and owns its server config.
_Avoid_: Host, owner

**Account**:
A person known to a forge-pages server. It is created by redeeming an invite, or by the first management login.
_Avoid_: User (ambiguous with forge users), member, login

**Management session**:
One browser or CLI login belonging to an account. The TUI uses the CLI login. Revocation affects that login across its tabs or commands.

**Viewer session**:
Access to protected content. Viewing a site never grants management rights.

**Capability**:
An action the server reports as available to the caller on a resource. The server checks authorization again when the action runs.

**Admin**:
An account allowed to create invites and manage other accounts.
_Avoid_: Superuser, root

**Invite**:
A single-use, expiring code that lets one new account join the server.
_Avoid_: Invitation link, signup code

**Forge**:
A git hosting service (one GitHub, GitLab or Forgejo/Gitea instance), identified by its host name.
_Avoid_: Provider, git host, SCM

**Forge identity**:
A forge user linked to an account. One account can link several identities, on different forges or on the same one.
_Avoid_: Connection, linked account

**Namespace**:
A forge user or organization/group that contains repositories.
_Avoid_: Owner, org, group (when the distinction doesn't matter)

**Enabled namespace**:
A namespace whose repositories are allowed to deploy to this server. It exists once per server and is shared by its members.
_Avoid_: Allowed org, whitelisted owner

**Member** (of a namespace):
A forge identity that proved on the forge that it owns or administers an enabled namespace. It grants no power over projects.
_Avoid_: Owner, steward, enabler

**Orphaned namespace**:
An enabled org/group namespace with no members. It keeps deploying but is shown with a warning.
_Avoid_: Abandoned, unowned

## Sites

**Project**:
The site belonging to exactly one forge repository. The repository is its identity. Registration reserves the name before activation, so a project can have zero deployments.
_Avoid_: Site, app, page

**Project name**:
The DNS label a project is served under. It defaults to `<repo>`, or `<repo>-<owner>` when that is taken, and stays bound to its project once taken.
_Avoid_: Slug, subdomain

**Deployment**:
One immutable upload of built site files for a project, together with the repo config it was deployed with.
_Avoid_: Build, release, upload

**Production**:
A project's main environment. Only the production branch can deploy to it, and it is reachable at the project name and its custom domains.
_Avoid_: Live, main site, prod environment

**Production branch**:
The single branch allowed to deploy production for a project.
_Avoid_: Default branch (that's a forge concept and may differ), main

**Preview**:
A temporary environment for one open pull/merge request, reachable at `pr-<number>.<project name>`.
_Avoid_: Review app, staging, branch deploy

**Rollback**:
Making an earlier production deployment active again.
_Avoid_: Revert, undo

**Custom domain**:
A domain the project's owners control that serves the project's production, once DNS proves the link and TLS is ready. A project can have several.
_Avoid_: Vanity domain, CNAME

**Primary domain**:
The first name in the configured list. It becomes the production URL and redirect target once verified and TLS-ready. A retained previous primary may remain active during a transition.
_Avoid_: Main domain, canonical host, apex

**Preview wildcard**:
The certificate covering every preview of one project, e.g. `*.docs.pages.example.com`. It is required from the first preview request until project deletion.

**TLS readiness**:
The server has a usable certificate and key for the hostname and has provisioned any required managed routing records. Custom domains additionally require DNS verification before activation.

**Base domain**:
The domain under which the server serves every project name, e.g. `pages.example.com`.
_Avoid_: Root domain, pages domain

## Configuration and credentials

**Server config**:
The operator's single configuration file for a forge-pages server.
_Avoid_: Settings, global config

**Repo config**:
The optional `forge-pages.yml` in a repository, describing how its site is served.
_Avoid_: Project config, site config, pages config

**CI identity token**:
The short-lived OIDC token a forge's CI issues to a job, which proves which repository and ref the job runs for.
_Avoid_: JWT, OIDC token (without context), job token

**Viewer**:
Someone visiting a site. Viewing does not require a forge-pages account.

**Access policy**:
The rule for visiting production or a preview. Its effective mode is public, password or private. An inherited policy follows its parent.

**Explicit read access**:
Repository read access granted through ownership, collaboration or inherited team or group rights. Visibility alone does not count.

**Project token**:
A secret scoped to one repository with independent read and deployment permissions for previews and production. Replaces the deploy token in the [protection design](docs/spec/11-protection.md).
_Avoid_: API key, static token, PAT

**Preview comment**:
The single, continually updated pull request comment that links to a preview.
_Avoid_: Bot comment, PR message
