#!/usr/bin/env bash
# Version, commit and tag a release from the pending changesets. Run with --help for usage.
set -euo pipefail

usage() {
  cat <<'USAGE'
Version, commit and tag a release from the pending changesets.

  pnpm release:beta   x.y.z-beta.n (enters Changesets' beta pre mode if needed)
  pnpm release        x.y.z (leaves beta pre mode if it's active)

Writes CHANGELOG.md, package.json and infrastructure/versions.env (and, for stable releases, the
GitLab component version in the docs and examples), commits "chore(release): <version>" and creates
the annotated tag v<version>. Push the tag to run .github/workflows/release.yml:

  git push --atomic origin main v<version>
USAGE
  exit "${1:-0}"
}
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

case ${1:-} in
  stable | beta) channel=$1 ;;
  -h | --help) usage ;;
  *) usage 2 ;;
esac

cd "$(dirname "$0")/.."

[[ -z $(git status --porcelain) ]] || die "the working tree isn't clean; commit or stash your changes first"
branch=$(git symbolic-ref --quiet --short HEAD || true)
[[ $branch == main ]] || die "releases are cut from main, not ${branch:-a detached HEAD}"

# The tree was clean, so a failed run can be rolled back completely.
rollback() { git reset --quiet --hard HEAD && git clean -fdq -- .changeset CHANGELOG.md; }
trap 'rollback' ERR

pkg_version() { node -p 'require("./package.json").version'; }
pre_tag() { node -p 'require("./.changeset/pre.json").tag'; }

if [[ $channel == beta ]]; then
  if [[ -f .changeset/pre.json ]]; then
    [[ $(pre_tag) == beta ]] || die "Changesets is in '$(pre_tag)' pre mode, expected beta"
  else
    pnpm -s changeset pre enter beta
  fi
elif [[ -f .changeset/pre.json ]]; then
  pnpm -s changeset pre exit
fi

before=$(pkg_version)
pnpm -s changeset version
version=$(pkg_version)
if [[ $version == "$before" ]]; then
  rollback
  die "no unreleased changesets (still $version); add one with pnpm changeset"
fi
tag=v$version
if git rev-parse --quiet --verify "refs/tags/$tag" >/dev/null; then
  rollback
  die "tag $tag already exists"
fi

# Docs and examples that pin the GitLab CI/CD component; they follow stable releases only.
component_docs=(README.md docs/spec/07-ci-integrations.md cli/ci/gitlab/README.md examples/workflows/gitlab-ci.yml
  cli/internal/tui/management.go web/projects/management/src/features/ci-snippets.ts)
[[ $channel == stable ]] || component_docs=()

# ${arr[@]+…}: an empty array under `set -u` breaks bash 3.2 (macOS).
node - "$version" ${component_docs[@]+"${component_docs[@]}"} <<'NODE'
const fs = require("node:fs");
const [version, ...componentDocs] = process.argv.slice(2);

const path = "infrastructure/versions.env";
const contents = fs.readFileSync(path, "utf8");
const pin = /^FORGE_PAGES_VERSION=.*$/gm;
if ([...contents.matchAll(pin)].length !== 1) {
  throw new Error(`${path} must contain exactly one FORGE_PAGES_VERSION assignment`);
}
fs.writeFileSync(path, contents.replace(pin, `FORGE_PAGES_VERSION="${version}"`));

const component = /(\/forge-pages-ci\/deploy@)\d+\.\d+\.\d+(?:-beta\.\d+)?/g;
for (const doc of componentDocs) {
  const text = fs.readFileSync(doc, "utf8");
  if (text.search(component) === -1) throw new Error(`${doc} has no forge-pages-ci/deploy@<version> reference`);
  fs.writeFileSync(doc, text.replace(component, `$1${version}`));
}
NODE

formatted=(package.json)
if [[ -f .changeset/pre.json ]]; then formatted+=(.changeset/pre.json); fi
pnpm -s prettier --write --log-level warn "${formatted[@]}"
git add -A -- package.json CHANGELOG.md .changeset infrastructure/versions.env ${component_docs[@]+"${component_docs[@]}"}
git commit --quiet -m "chore(release): $version"
git tag -a "$tag" -m "forge-pages $version"
trap - ERR

printf 'Committed and tagged %s. Push it to release:\n\n  git push --atomic origin main %s\n' "$tag" "$tag"
