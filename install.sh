#!/bin/sh
# Install git-pages: the binary, the git-pages(1) man page and (optionally) the `gp` short name.
#
#   curl -fsSL https://github.com/git-pages/git-pages/releases/latest/download/install.sh | sh
#   sh install.sh [--version x.y.z] [--prefix DIR] [--no-gp]
#
#   --version   release to install (default: latest)
#   --prefix    install prefix (default: /usr/local if writable, else ~/.local)
#   --no-gp     don't create the `gp` symlink
set -eu

REPO_URL=https://github.com/git-pages/git-pages
version=latest
prefix=
gp=true

while [ $# -gt 0 ]; do
  case $1 in
    --version) version=$2; shift 2 ;;
    --version=*) version=${1#*=}; shift ;;
    --prefix) prefix=$2; shift 2 ;;
    --prefix=*) prefix=${1#*=}; shift ;;
    --no-gp) gp=false; shift ;;
    -h | --help) sed -n '2,10p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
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

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM
archive=git-pages_${version}_${os}_${arch}.tar.gz
say "downloading git-pages $version ($os/$arch)"
curl -fsSL -o "$tmp/$archive" "$REPO_URL/releases/download/$version/$archive"
curl -fsSL -o "$tmp/checksums.txt" "$REPO_URL/releases/download/$version/checksums.txt"
(
  cd "$tmp"
  if command -v sha256sum >/dev/null 2>&1; then grep " $archive\$" checksums.txt | sha256sum -c - >/dev/null
  else grep " $archive\$" checksums.txt | shasum -a 256 -c - >/dev/null
  fi
) || die "checksum mismatch for $archive"
tar -xzf "$tmp/$archive" -C "$tmp"

mkdir -p "$bindir" "$mandir"
install -m 0755 "$tmp/git-pages" "$bindir/git-pages"
say "installed $bindir/git-pages"
if ls "$tmp"/man/*.1 >/dev/null 2>&1; then
  install -m 0644 "$tmp"/man/*.1 "$mandir/"
  say "installed man pages to $mandir (git pages --help)"
fi

# `gp` is optional: skip it if the name already means something else (e.g. PARI/GP).
if $gp; then
  existing=$(command -v gp 2>/dev/null || true)
  if [ -n "$existing" ] && [ "$existing" != "$bindir/gp" ]; then
    warn "'gp' already resolves to $existing; not creating the gp symlink (use 'git pages' instead)"
  elif [ -e "$bindir/gp" ] && [ ! -L "$bindir/gp" ]; then
    warn "$bindir/gp exists and isn't a symlink; not touching it"
  else
    ln -sf git-pages "$bindir/gp"
    say "created $bindir/gp → git-pages"
  fi
fi

case :$PATH: in
  *:"$bindir":*) ;;
  *) warn "$bindir is not on your PATH; add it to use 'git pages'" ;;
esac
say "done. Run 'git pages doctor' to check your setup."
