# Changesets

Every user-visible change gets a changeset: run `pnpm changeset`, pick the bump (`patch`/`minor`/`major`) for `forge-pages`, and describe the change for the changelog.

On release, `pnpm release` (or `pnpm release:beta`) consumes the changesets, bumps `package.json`, writes `CHANGELOG.md`, commits, and tags `vx.y.z` (or `vx.y.z-beta.n`). Pushing the tag triggers `release.yml`, which uses the changelog section as release notes.
