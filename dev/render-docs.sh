#!/usr/bin/env bash
# Render repository docs and the OpenAPI reference to static HTML (used by .github/workflows/docs.yml).
#
#   dev/render-docs.sh [out-dir]   default: site
#
# Keeps the repository layout so relative links between Markdown files keep working.
# Needs `pnpm install` (marked and swagger-ui-dist).
set -euo pipefail

usage() {
  cat <<'USAGE'
Render repository docs and the OpenAPI reference to static HTML.

  dev/render-docs.sh [out-dir]   (default: site)
USAGE
}
case ${1:-} in -h | --help) usage; exit 0 ;; esac

cd "$(dirname "$0")/.."
out=${1:-site}

mkdir -p "$out"
find README.md GLOSSARY.md WEB_PLAN.md docs -name '*.md' | while read -r f; do
  dest="$out/${f%.md}.html"
  mkdir -p "$(dirname "$dest")"
  title=$(grep -m1 '^# ' "$f" | sed 's/^# //')
  {
    printf '<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width">'
    printf '<title>%s · forge-pages</title>' "$title"
    printf '<link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/water.css@2.1.1/out/water.min.css">'
    sed -E 's/\.md(#[^)]*)?\)/.html\1)/g' "$f" | pnpm exec marked --gfm
  } >"$dest"
done
mkdir -p "$out/api" "$out/docs/branding"
cp docs/branding/logo.png "$out/docs/branding/"
cp openapi/forge-pages.yaml node_modules/swagger-ui-dist/{swagger-ui.css,swagger-ui-bundle.js,LICENSE,NOTICE} "$out/api/"
cp dev/api-reference.html "$out/api/index.html"
sed -i.bak 's|href="openapi/forge-pages.yaml"|href="api/index.html"|g' "$out/README.html"
rm "$out/README.html.bak"
cp "$out/README.html" "$out/index.html"
echo "rendered to $out/"
