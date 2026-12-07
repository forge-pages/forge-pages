#!/usr/bin/env bash
# Idempotent seeding for the `forgejo` compose profile (Forgejo ≥ 15 with Actions + OIDC).
# `make dev-deps-forgejo` starts the containers and runs it.
#
# Creates:
#   - users forgejo-admin (site admin), alice (owner of org acme), bob (team "writers": write on acme/docs)
#     all with password $PASSWORD (default: forge-pages)
#   - an OAuth2 app "forge-pages" for the server at $FORGE_PAGES_URL (default http://localhost:8080);
#     credentials go to dev/forgejo.local.env (FORGEJO_OAUTH_CLIENT_ID / FORGEJO_OAUTH_CLIENT_SECRET)
#   - repo acme/docs from examples/static-site + .forgejo/workflows/pages.yml
#   - a linux forge-pages binary in .data/forgejo/bin, mounted into job containers at /opt/forge-pages-bin
#   - a registered runner (label `docker`, config from dev/forgejo/runner-config.yml), started with the
#     compose profile forgejo-runner
set -euo pipefail

cd "$(dirname "$0")/../.."
root=$PWD
url=${FORGEJO_URL:-http://localhost:3000}
pass=${PASSWORD:-forge-pages}
server_url=${FORGE_PAGES_URL:-http://localhost:8080}
callback="$server_url/auth/${url#*://}/callback" # the forge's host is its config key in the server
dc=(docker compose -f compose-dev.yml --profile forgejo --profile forgejo-runner)

log() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
die() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }
api() { # api <user> <method> <path> [json]
  local user=$1 method=$2 path=$3 body=${4:-}
  curl -fsS -u "$user:$pass" -X "$method" -H 'Content-Type: application/json' \
    ${body:+--data "$body"} "$url/api/v1$path"
}
exists() { curl -fsS -o /dev/null -u "forgejo-admin:$pass" "$url/api/v1$1"; }

log "waiting for Forgejo at $url"
ready=false
for _ in $(seq 60); do
  if curl -fsS -o /dev/null "$url/api/healthz"; then ready=true; break; fi
  sleep 2
done
$ready || die "Forgejo at $url isn't healthy after 2 minutes; check: ${dc[*]} logs forgejo"

log "users"
if ! curl -fsS -o /dev/null "$url/api/v1/users/forgejo-admin"; then
  "${dc[@]}" exec -T -u git forgejo forgejo admin user create --admin --username forgejo-admin \
    --password "$pass" --email admin@forgejo.localhost --must-change-password=false >/dev/null
fi
for u in alice bob; do
  exists "/users/$u" || api forgejo-admin POST /admin/users \
    "{\"username\":\"$u\",\"email\":\"$u@forgejo.localhost\",\"password\":\"$pass\",\"must_change_password\":false}" >/dev/null
done

log "OAuth2 app for forge-pages ($callback)"
envfile=dev/forgejo.local.env
if [[ ! -s $envfile ]]; then
  # Apps can't be read back with their secret, so recreate it when the env file is missing.
  for id in $(api forgejo-admin GET /user/applications/oauth2 | jq -r '.[] | select(.name=="forge-pages") | .id'); do
    api forgejo-admin DELETE "/user/applications/oauth2/$id" >/dev/null
  done
  app=$(api forgejo-admin POST /user/applications/oauth2 "$(jq -nc --arg cb "$callback" \
    '{name: "forge-pages", confidential_client: true, redirect_uris: [$cb]}')")
  {
    echo "FORGEJO_OAUTH_CLIENT_ID=$(jq -r .client_id <<<"$app")"
    echo "FORGEJO_OAUTH_CLIENT_SECRET=$(jq -r .client_secret <<<"$app")"
  } >"$envfile"
fi

log "org acme, repo acme/docs, team writers"
exists /orgs/acme || api alice POST /orgs '{"username":"acme","visibility":"public"}' >/dev/null
exists /repos/acme/docs || api alice POST /orgs/acme/repos '{"name":"docs","default_branch":"main"}' >/dev/null
api alice PATCH /repos/acme/docs '{"has_actions":true}' >/dev/null
team=$(api alice GET /orgs/acme/teams | jq -r '.[] | select(.name=="writers") | .id')
if [[ -z $team ]]; then
  team=$(api alice POST /orgs/acme/teams \
    '{"name":"writers","permission":"write","units":["repo.code","repo.pulls","repo.issues","repo.actions"]}' | jq -r .id)
fi
api alice PUT "/teams/$team/members/bob" >/dev/null
api alice PUT "/teams/$team/repos/acme/docs" >/dev/null

# (Re)push when the workflow is missing or differs from dev/forgejo/pages.yml.
remote_wf=$(curl -fsS -u "alice:$pass" "$url/api/v1/repos/acme/docs/raw/.forgejo/workflows/pages.yml" 2>/dev/null || true)
if [[ $remote_wf != "$(cat dev/forgejo/pages.yml)" ]]; then
  log "pushing examples/static-site + workflow"
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  remote="http://alice:$pass@${url#http://}/acme/docs.git"
  git clone -q "$remote" "$tmp" 2>/dev/null || git -C "$tmp" init -q
  git -C "$tmp" checkout -q -B main
  cp -R examples/static-site/. "$tmp/"
  mkdir -p "$tmp/.forgejo/workflows"
  cp dev/forgejo/pages.yml "$tmp/.forgejo/workflows/pages.yml"
  git -C "$tmp" -c user.name=alice -c user.email=alice@forgejo.localhost add -A
  git -C "$tmp" -c user.name=alice -c user.email=alice@forgejo.localhost commit -qm "Update site and pages workflow"
  git -C "$tmp" push -q "$remote" main
fi

log "building linux forge-pages binary for job containers"
arch=$(docker info --format '{{.Architecture}}')
case $arch in x86_64 | amd64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; esac
bindir=$root/.data/forgejo/bin
mkdir -p "$bindir"
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -o "$bindir/forge-pages" ./cli/cmd/forge-pages

log "runner"
node=$(<.node-version)
label="docker:docker://node:$node-bookworm"
runner=("${dc[@]}" run --rm --no-deps -T forgejo-runner)
if ! "${runner[@]}" test -f /data/.runner; then
  token=$("${dc[@]}" exec -T -u git forgejo forgejo actions generate-runner-token | tr -d '\r')
  "${runner[@]}" forgejo-runner register --no-interactive --instance http://forgejo:3000 \
    --token "$token" --name dev-runner --labels "$label"
fi
config=$(<dev/forgejo/runner-config.yml)
config=${config//@BINDIR@/$bindir}
config=${config//@NODE_VERSION@/$node}
"${runner[@]}" sh -c 'cat >/data/config.yml' <<<"$config"
"${dc[@]}" up -d --force-recreate --no-deps forgejo-runner

log "done"
echo "  Forgejo:   $url (alice / bob / forgejo-admin, password: $pass)"
echo "  OAuth app: $envfile (make run and make e2e load it)"
echo "  Repo:      $url/acme/docs → http://docs.pages.localhost:8080 once the workflow ran"
