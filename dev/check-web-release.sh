#!/usr/bin/env bash
# Check the final binary, including disabled mode, against an isolated empty data directory.
set -euo pipefail

bin=${1:-dist/forge-pages-server}
tmp=$(mktemp -d)
pid=
stop_server() {
  if [[ -n $pid ]]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" || true
    pid=
  fi
}
trap 'stop_server; rm -rf "$tmp"' EXIT

port=${WEB_CHECK_PORT:-18480}
base="http://localhost:$port"
cat > "$tmp/server.yml" <<YAML
public_url: $base
base_domain: pages.localhost
listen: "127.0.0.1:$port"
internal_listen: "127.0.0.1:$((port+1))"
data_dir: $tmp/data
encryption_key: $(openssl rand -base64 32)
YAML

"$bin" version --json | jq -e '.devseed == false and .viewer_ui == true and .management_ui == true' >/dev/null
for mode in default disabled; do
  if [[ $mode == disabled ]]; then
    printf 'web:\n  enabled: false\n' >> "$tmp/server.yml"
  fi
  "$bin" --config "$tmp/server.yml" > "$tmp/log" 2>&1 &
  pid=$!
  if ! curl -4fsS --retry 5 --retry-connrefused "$base/healthz" >/dev/null || ! kill -0 "$pid"; then
    cat "$tmp/log" >&2
    exit 1
  fi
  curl -4fsS "$base/auth/viewer/" -o "$tmp/viewer"
  grep -q '/auth/viewer/' "$tmp/viewer"
  curl -4fsS "$base/" -o "$tmp/root"
  if [[ $mode == default ]]; then
    curl -4fsS "$base/projects/example/settings" -o "$tmp/deep"
    # Only the Angular style nonce varies between requests.
    for page in root deep; do
      grep -Eq '<fp-root ngcspnonce="[^"]+"' "$tmp/$page"
      sed -E 's/(<fp-root ngcspnonce=")[^"]+"/\1"/' "$tmp/$page" > "$tmp/$page.normalized"
    done
    cmp "$tmp/root.normalized" "$tmp/deep.normalized"
  else
    grep -q 'git pages login' "$tmp/root"
    test "$(curl -4sS -o /dev/null -w '%{http_code}' "$base/projects")" = 404
  fi
  stop_server
done
