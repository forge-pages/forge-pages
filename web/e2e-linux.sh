#!/usr/bin/env bash
# Run the Playwright suite in the pinned Playwright image on linux/amd64, the
# environment of the CI "Angular and Playwright" job, so the committed Linux
# screenshot baselines match CI. Extra arguments go to `playwright test`, for
# example `--update-snapshots` to refresh web/e2e/baselines/linux.
#
# The working tree is copied into the container (without node_modules, .git and
# build output); only baselines (when updated) and test results come back.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
version=$(node -p "require('$root/web/node_modules/@playwright/test/package.json').version")
go_version=$(sed -n 's/^go //p' "$root/go.mod")
pnpm_version=$(node -p "require('$root/package.json').packageManager.split('@')[1]")
results="$root/web/test-results/linux"
rm -rf "$results" && mkdir -p "$results"

docker run --rm --platform linux/amd64 --ipc=host --init \
  -v "$root:/src:ro" \
  -v "$root/web/e2e/baselines/linux:/baselines" \
  -v "$results:/results" \
  -v "$(go env GOMODCACHE)/cache/download:/goproxy:ro" \
  -v forge-pages-e2e-linux:/cache \
  -e GO_VERSION="$go_version" -e PNPM_VERSION="$pnpm_version" \
  -e GOPROXY=file:///goproxy,https://proxy.golang.org -e GOFLAGS=-modcacherw \
  -e GOMODCACHE=/cache/gomod -e GOCACHE=/cache/gobuild -e npm_config_store_dir=/cache/pnpm \
  -e CI=1 \
  "mcr.microsoft.com/playwright:v$version-noble" bash -euo pipefail -c '
    if [[ ! -x /cache/go-$GO_VERSION/bin/go ]]; then
      rm -rf /cache/go-$GO_VERSION && mkdir -p /cache/go-$GO_VERSION
      curl -fsSL https://go.dev/dl/go$GO_VERSION.linux-amd64.tar.gz | tar -xz --strip-components=1 -C /cache/go-$GO_VERSION
    fi
    export PATH=/cache/go-$GO_VERSION/bin:$PATH
    npm install -g --silent pnpm@$PNPM_VERSION
    mkdir /work
    tar -C /src --exclude=./.git --exclude=./node_modules --exclude=./web/node_modules --exclude=./web/.angular \
      --exclude=./web/test-results --exclude=./.data --exclude=./dist -cf - . | tar -C /work -xf -
    cd /work
    pnpm install --frozen-lockfile --silent
    pnpm --filter web build >/dev/null
    cd web
    update=false
    [[ " $* " == *" --update-snapshots"* || " $* " == *" -u "* ]] && update=true
    status=0
    pnpm exec tsc -p tsconfig.e2e.json
    pnpm exec playwright test "$@" || status=$?
    cp -R test-results/. /results/ 2>/dev/null || true
    if $update && [[ $status == 0 ]]; then
      # A filtered update may cover just one screen. Keep all other baselines intact.
      cp e2e/baselines/linux/*.png /baselines/
    fi
    exit $status
  ' bash "$@"
