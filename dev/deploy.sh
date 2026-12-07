#!/usr/bin/env bash
# Deploy a directory to the local dev server as if from CI, without CI:
# mints a CI identity token from the fake forge, then runs `forge-pages deploy`.
#
#   dev/deploy.sh <dir> [pr-number] [repo] [ref]
#     dir        site directory, e.g. examples/static-site
#     pr-number  deploy preview pr-<n> instead of production
#     repo       fake forge repo (default: acme/docs → http://docs-acme.pages.localhost:8080)
#     ref        token ref (default: refs/heads/main, or refs/pull/<n>/merge for previews)
#
# Env: SHAPE=github|gitlab|forgejo (token claim shape, default github)
#      SERVER (default http://localhost:8080), FAKEFORGE (default http://localhost:9000)
#      CONTAINER=1 runs the CLI via `docker compose run --rm cli` (containerised mode)
set -euo pipefail

usage() { sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'; exit "${1:-0}"; }
[[ $# -ge 1 && $1 != -h && $1 != --help ]] || usage $(( $# == 0 ))

dir=$1
pr=${2:-}
repo=${3:-acme/docs}
server=${SERVER:-http://localhost:8080}
fakeforge=${FAKEFORGE:-http://localhost:9000}
shape=${SHAPE:-github}

if [[ -n $pr ]]; then
  [[ $pr =~ ^[0-9]+$ ]] || { echo "error: pr-number must be numeric" >&2; exit 2; }
  ref=${4:-refs/pull/$pr/merge}
else
  ref=${4:-refs/heads/main}
fi

# The token's audience must match the server's oidc.audience, which differs between the host server
# (dev/server.dev.yml) and the containerised one (dev/server.container.yml). Ask the server.
aud=$(curl -fsS "$server/api/v1/server" 2>/dev/null | sed -nE 's/.*"audience": *"([^"]*)".*/\1/p' || true)
if [[ -z $aud ]]; then
  aud=$server
  [[ -n ${CONTAINER:-} ]] && aud=http://forge-pages:8080
fi

cd "$(dirname "$0")/.."
token=$(curl -fsS --get "$fakeforge/mint" \
  --data-urlencode "repo=$repo" --data-urlencode "ref=$ref" \
  --data-urlencode "aud=$aud" --data-urlencode "shape=$shape")

args=(deploy "$dir")
# The examples keep their forge-pages.yml next to the site; real repos keep it at the repo root.
[[ -f $dir/forge-pages.yml ]] && args+=(--config "$dir/forge-pages.yml")
[[ -n $pr ]] && args+=(--preview "$pr") || args+=(--production)

if [[ -n ${CONTAINER:-} ]]; then
  FORGE_PAGES_ID_TOKEN=$token exec docker compose -f compose-dev.yml -f compose-server.yml \
    run --rm cli "${args[@]}" --no-comment
fi

FORGE_PAGES_ID_TOKEN=$token exec go run ./cli/cmd/forge-pages "${args[@]}" --server "$server" --no-comment
