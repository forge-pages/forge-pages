# Changesets

Every user-visible change gets a changeset: run `pnpm changeset`, pick the bump (`patch`/`minor`/`major`) for `forge-pages`, and describe the change for the changelog.

On release, `pnpm version` consumes the changesets, bumps `package.json` and writes `CHANGELOG.md`. Tagging that version (`x.y.z` or `x.y.z-beta.n`) triggers `release.yml`, which uses the changelog section as release notes.
