#!/usr/bin/env bash
# Render README.md, GLOSSARY.md and docs/**/*.md to static HTML (used by .github/workflows/docs.yml).
#
#   dev/render-docs.sh [out-dir]   default: site
#
# Keeps the repository layout so relative links between Markdown files keep working.
# Needs `pnpm install` (marked).
set -euo pipefail

usage() {
  cat <<'USAGE'
Render README.md, GLOSSARY.md and docs/**/*.md to static HTML.

  dev/render-docs.sh [out-dir]   (default: site)
USAGE
}
case ${1:-} in -h | --help) usage; exit 0 ;; esac

cd "$(dirname "$0")/.."
out=${1:-site}

mkdir -p "$out"
find README.md GLOSSARY.md docs -name '*.md' | while read -r f; do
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
cp "$out/README.html" "$out/index.html"
echo "rendered to $out/"
