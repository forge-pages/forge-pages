#!/usr/bin/env bash
# Generate a separate pair of local configs. Never modify a running server or its data.
set -euo pipefail
cd "$(dirname "$0")/.."
dest=.data/dashboard
mkdir -p "$dest"
cp dev/fakeforge/seed.yml "$dest/forge.yml"
sed -e 's|^data_dir: .*|data_dir: .data/dashboard/data|' \
    -e 's|^listen: .*|listen: "127.0.0.1:8080"|' \
    -e '/^devseed:/,$d' dev/server.yml > "$dest/server.yml"
cat >> "$dest/server.yml" <<'YAML'
devseed:
  accounts:
    - name: alice
      role: admin
      identities: [{ forge: fakeforge, user_id: "1", username: alice }]
      expiring_session: true
    - name: bob
      identities: [{ forge: fakeforge, user_id: "2", username: bob }]
    - name: carol
      identities: [{ forge: fakeforge, user_id: "3", username: carol }]
  namespaces:
    - { forge: fakeforge, id: "100", path: acme, kind: org, members: [fakeforge/alice] }
    - { forge: fakeforge, id: "101", path: archive, kind: org }
  projects:
YAML
for n in {1..105}; do
  name=$(printf 'demo-%03d' "$n")
  id=$((2000 + n))
  printf '  - { id: %d, owner: acme, name: %s, private: %s, permissions: { bob: write, carol: read } }\n' \
    "$id" "$name" "$([[ $((n % 2)) == 0 ]] && echo true || echo false)" >> "$dest/forge.yml"
  printf '    - { forge: fakeforge, id: "%d", name: %s, namespace: acme, namespace_id: "100", pending_pr: %d }\n' \
    "$id" "$name" "$((n % 3))" >> "$dest/server.yml"
done
printf '%s\n' 'Start in separate terminals from the repository root:' \
  'go run ./dev/fakeforge/cmd/fakeforge -addr 127.0.0.1:9000 -config .data/dashboard/forge.yml' \
  'make run DEV_CONFIG=.data/dashboard/server.yml'
