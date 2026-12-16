#!/usr/bin/env bash
# Exercise the release helper with Docker Compose without starting services.
set -euo pipefail
cd "$(dirname "$0")/../infrastructure"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp fp-infra versions.env _base.yml prod.yml local.yml server.example.yml "$tmp/"
cd "$tmp"
unset FORGE_PAGES_BASE_DOMAIN BASE_DOMAIN CADDY_IMAGE

# A pre-wildcard installation has no Porkbun keys in .env.
printf 'ACME_EMAIL=ops@example.com\n' >.env
printf 'pages.test\n\nkey\nsecret\n' | ./fp-infra setup
grep -qx 'PORKBUN_API_KEY=key' .env
grep -qx 'PORKBUN_API_SECRET_KEY=secret' .env
. ./versions.env
version=$(DOCKER_HOST=unix://"$tmp/missing.sock" ./fp-infra version)
grep -Fq "pinned: forge-pages $FORGE_PAGES_VERSION, $CADDY_IMAGE" <<<"$version"

check_domain() {
  local config
  config=$(./fp-infra config | sed 's/^[[:space:]]*//')
  grep -Fxq "BASE_DOMAIN: $1" <<<"$config"
  grep -Fxq "FORGE_PAGES_BASE_DOMAIN: $1" <<<"$config"
  grep -Fq "image: $CADDY_IMAGE" <<<"$config"
}

check_domain pages.test
echo 'base_domain: "${BASE_DOMAIN}"' >server.yml
echo 'BASE_DOMAIN=legacy.test' >>.env
check_domain legacy.test
echo 'base_domain: pages.${ZONE:-example.test}' >server.yml
check_domain pages.example.test
echo 'ZONE=custom.test' >>.env
check_domain pages.custom.test
echo 'FORGE_PAGES_BASE_DOMAIN=override.test' >>.env
check_domain override.test
echo "public_url: https://pages.test" >>server.yml
FORGE_PAGES_BASE_DOMAIN=shell.test check_domain shell.test
printf '\n\n\n' | ./fp-infra setup
grep -qx 'public_url: https://override.test' server.yml
grep -qx 'PORKBUN_API_SECRET_KEY=secret' .env
