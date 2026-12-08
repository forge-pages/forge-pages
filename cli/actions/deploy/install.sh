#!/bin/sh
# Install forge-pages, the git-pages subcommand, the man pages, and the optional fp alias.
# Run with --help for usage. The one installer for release binaries: published as a release asset
# (install.sh) and used by the deploy action next to it.
set -eu

usage() {
  cat <<'USAGE'
Install forge-pages, the git-pages subcommand, the man pages, and the optional fp alias.

  curl -fsSL https://github.com/forge-pages/forge-pages/releases/latest/download/install.sh | sh
  curl -fsSL .../install.sh | sh -s -- [--version x.y.z] [--prefix DIR] [--no-fp]

  --version   release to install: x.y.z, x.y.z-beta.n or latest (default: latest)
  --prefix    install prefix (default: /usr/local if writable, else ~/.local)
  --no-fp     don't create the `fp` symlink
USAGE
}

RELEASE_REPO=github.com/forge-pages/forge-pages
REPO_URL=https://$RELEASE_REPO
version=latest
prefix=
fp=true

while [ $# -gt 0 ]; do
  case $1 in
    --version) version=$2; shift 2 ;;
    --version=*) version=${1#*=}; shift ;;
    --prefix) prefix=$2; shift 2 ;;
    --prefix=*) prefix=${1#*=}; shift ;;
    --no-fp) fp=false; shift ;;
    -h | --help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done

say() { printf '%s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || die "$1 is required"; }
need curl
need tar

case $(uname -s) in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) die "unsupported OS $(uname -s); download a release manually from $REPO_URL/releases" ;;
esac
case $(uname -m) in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) die "unsupported architecture $(uname -m)" ;;
esac

if [ -z "$prefix" ]; then
  if [ -w /usr/local/bin ]; then prefix=/usr/local; else prefix=$HOME/.local; fi
fi
bindir=$prefix/bin
mandir=$prefix/share/man/man1

if [ "$version" = latest ]; then
  version=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$REPO_URL/releases/latest")
  version=${version##*/}
fi
version=${version#v}
# The version ends up in URLs and file names; accept release versions only.
printf '%s\n' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-beta\.[0-9]+)?$' ||
  die "invalid release version '$version' (expected x.y.z or x.y.z-beta.n)"
tag=v$version # release tags are v-prefixed; archive names aren't

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM
archive=forge-pages_${version}_${os}_${arch}.tar.gz
say "downloading forge-pages $version ($os/$arch)"
curl -fsSL -o "$tmp/$archive" "$REPO_URL/releases/download/$tag/$archive"
curl -fsSL -o "$tmp/checksums.txt" "$REPO_URL/releases/download/$tag/checksums.txt"
# Exact file-name match (a grep pattern would treat the dots in the name as wildcards).
awk -v file="$archive" '$2 == file' "$tmp/checksums.txt" >"$tmp/archive.sha256"
[ -s "$tmp/archive.sha256" ] || die "checksums.txt has no entry for $archive"
(
  cd "$tmp"
  if command -v sha256sum >/dev/null 2>&1; then sha256sum -c archive.sha256 >/dev/null
  else shasum -a 256 -c archive.sha256 >/dev/null
  fi
) || die "checksum mismatch for $archive"
tar -xzf "$tmp/$archive" -C "$tmp"

mkdir -p "$bindir" "$mandir"
install -m 0755 "$tmp/forge-pages" "$bindir/forge-pages"
say "installed $bindir/forge-pages"
if ls "$tmp"/man/*.1 >/dev/null 2>&1; then
  install -m 0644 "$tmp"/man/*.1 "$mandir/"
  say "installed man pages to $mandir (git pages --help)"
fi

install_alias() {
  alias_name=$1
  alias_path=$bindir/$alias_name
  if [ -L "$alias_path" ] && [ "$(readlink "$alias_path")" = forge-pages ]; then
    return
  fi
  existing=$(command -v "$alias_name" 2>/dev/null || true)
  if [ -e "$alias_path" ] || [ -L "$alias_path" ] || [ -n "$existing" ]; then
    warn "'$alias_name' already exists at ${existing:-$alias_path}; run 'forge-pages alias install --force' to replace the alias in the install directory"
    return
  fi
  ln -s forge-pages "$alias_path"
  say "created $alias_path → forge-pages"
}

# git dispatches `git pages` to the git-pages executable.
install_alias git-pages
if $fp; then
  install_alias fp
fi

case :$PATH: in
  *:"$bindir":*) ;;
  *) warn "$bindir is not on your PATH; add it to use 'git pages'" ;;
esac
say "done. Run 'forge-pages doctor' to check your setup."
