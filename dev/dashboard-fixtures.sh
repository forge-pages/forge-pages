#!/usr/bin/env bash
# Generate a separate pair of local configs. Never modify a running server or its data.
set -euo pipefail
cd "$(dirname "$0")/.."
dest=.data/dashboard
mkdir -p "$dest"
# carol co-owns acme, so acme gets a second member an admin can remove. dave joined globex as an
# owner and lost the role on the forge, so globex shows a membership warning.
sed -e 's|owners: \[alice\]|owners: [alice, carol]|' \
    -e 's|^repos:|  - { id: 101, login: globex, owners: [carol], members: [dave] }\
repos:|' dev/fakeforge/seed.yml > "$dest/forge.yml"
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
    - name: dave
      identities: [{ forge: fakeforge, user_id: "4", username: dave }]
  namespaces:
    - { forge: fakeforge, id: "100", path: acme, kind: org, members: [fakeforge/alice, fakeforge/carol] }
    - { forge: fakeforge, id: "101", path: globex, kind: org, members: [fakeforge/carol, fakeforge/dave] }
    - { forge: fakeforge, id: "199", path: archive, kind: org }
    # A second, display-only forge host with nested GitLab-style groups. Only admins see its
    # projects: no account has an identity there.
    - { forge: gitlab.example, id: "500", path: acme, kind: org }
    - { forge: gitlab.example, id: "501", path: acme/web team, kind: org }
    - { forge: gitlab.example, id: "502", path: acme/web team/ops, kind: org }
  projects:
    - { forge: gitlab.example, id: "600", name: handbook, namespace: acme/web team/ops, namespace_id: "502", production_access: private }
    - { forge: gitlab.example, id: "601", name: runbook, namespace: acme/web team, namespace_id: "501" }
YAML
for n in {1..105}; do
  name=$(printf 'demo-%03d' "$n")
  id=$((2000 + n))
  printf '  - { id: %d, owner: acme, name: %s, private: %s, permissions: { bob: write, carol: read } }\n' \
    "$id" "$name" "$([[ $((n % 2)) == 0 ]] && echo true || echo false)" >> "$dest/forge.yml"
  printf '    - { forge: fakeforge, id: "%d", name: %s, namespace: acme, namespace_id: "100", pending_pr: %d, production_access: %s }\n' \
    "$id" "$name" "$((n % 3))" "$([[ $((n % 5)) == 0 ]] && echo private || echo public)" >> "$dest/server.yml"
done
printf '%s\n' 'Start in separate terminals from the repository root:' \
  'go run ./dev/fakeforge/cmd/fakeforge -addr 127.0.0.1:9000 -config .data/dashboard/forge.yml' \
  'make run DEV_CONFIG=.data/dashboard/server.yml'
