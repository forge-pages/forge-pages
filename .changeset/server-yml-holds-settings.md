---
"forge-pages": patch
---

The compose stack's `server.yml` now holds every server setting, and `.env` only secrets plus the values Caddy and `fp-infra` read. `fp-infra setup` writes the base domain and public URL into `server.yml` instead of `.env`, and `server.example.yml` references the encryption key explicitly. Existing setups keep working unchanged; re-running `fp-infra setup` moves the domain into `server.yml`.
