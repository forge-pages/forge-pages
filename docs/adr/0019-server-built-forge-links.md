# Build links to the forge on the server

Accepted for the [web management](../spec/12-web-management.md), the terminal UI and the CLI.

Clients guessed forge URLs from the host name. That fails for a forge on another port or path, and every forge type uses other paths for commits, branches and CI runs. Only the server knows each forge's type and `url`. It returns finished links, and clients show plain text without one.

Store facts, not URLs. Deployments keep the run, workflow and actor of their CI identity token as JSON in one column. Links are computed on read, so they follow a renamed repository or a changed `url`. They need no request to the forge, so they add no latency and use no rate limit.

## Consequences

A link doesn't prove that its page exists. A deleted branch or a renamed user leads to the forge's 404 page. A new forge type needs its own URL rules and tests. Forgejo addresses a run by its number in the repository and Gitea by its ID on the instance, so both are stored. Deployments with a project token have no recorded run. Everyone who can read a repository sees who triggered its deployments.
