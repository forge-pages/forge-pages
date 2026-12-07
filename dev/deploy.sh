#!/usr/bin/env bash
# Deploy a directory to the local dev server as if from CI, without CI: mints a CI identity token
# from the fake forge, then runs `forge-pages deploy`. Run with --help for usage.
set -euo pipefail

usage() {
  cat <<'USAGE'
Deploy a directory to the local dev server as if from CI.

  dev/deploy.sh <dir> [pr-number] [repo] [ref]
    dir        site directory, e.g. examples/static-site
    pr-number  deploy preview pr-<n> instead of production
    repo       fake forge repo (default: acme/docs → http://docs.pages.localhost:8080)
    ref        token ref (default: refs/heads/main, or refs/pull/<n>/merge for previews)

Env: SHAPE=github|gitlab|forgejo (token claim shape, default github)
     SERVER (default http://localhost:8080), FAKEFORGE (default http://localhost:9000)
     CONTAINER=1 runs the CLI via `docker compose run --rm cli` (containerised mode)
USAGE
  exit "${1:-0}"
}
[[ $# -ge 1 && $1 != -h && $1 != --help ]] || usage $(($# == 0 ? 2 : 0))

die() { printf 'error: %s\n' "$*" >&2; exit 1; }
command -v jq >/dev/null || die "jq is required"

dir=$1
pr=${2:-}
repo=${3:-acme/docs}
server=${SERVER:-http://localhost:8080}
fakeforge=${FAKEFORGE:-http://localhost:9000}
shape=${SHAPE:-github}

if [[ -n $pr ]]; then
  [[ $pr =~ ^[0-9]+$ ]] || die "pr-number must be numeric"
  ref=${4:-refs/pull/$pr/merge}
else
  ref=${4:-refs/heads/main}
fi

# The token's audience must match the server's oidc.audience, which differs between the host server
# and the containerised one (see dev/server.yml). Ask the server.
aud=$(curl -fsS "$server/api/v1/server" | jq -r '.audience // empty') ||
  die "can't reach the server at $server; start it with make run or make run-container"
[[ -n $aud ]] || die "$server/api/v1/server reported no OIDC audience"

cd "$(dirname "$0")/.."
token=$(curl -fsS --get "$fakeforge/mint" \
  --data-urlencode "repo=$repo" --data-urlencode "ref=$ref" \
  --data-urlencode "aud=$aud" --data-urlencode "shape=$shape")

args=(deploy "$dir")
# The examples keep their forge-pages.yml next to the site; real repos keep it at the repo root.
[[ -f $dir/forge-pages.yml ]] && args+=(--config "$dir/forge-pages.yml")
if [[ -n $pr ]]; then
  args+=(--preview "$pr")
else
  args+=(--production)
fi

if [[ -n ${CONTAINER:-} ]]; then
  FORGE_PAGES_ID_TOKEN=$token exec docker compose -f compose-dev.yml -f compose-server.yml \
    run --rm cli "${args[@]}" --no-comment
fi

FORGE_PAGES_ID_TOKEN=$token exec go run ./cli/cmd/forge-pages "${args[@]}" --server "$server" --no-comment
