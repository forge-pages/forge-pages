# Hostnames: `<project>.<base>` for production, `pr-<n>.<project>.<base>` for previews

Each project gets its own hostname `<project name>.<base domain>`, and each preview a sub-subdomain `pr-<n>.<project name>.<base domain>`. Subdomain-per-site gives every site and preview its own origin (isolation for untrusted PR content) and lets sites use absolute paths without a base-path setting. The project name defaults to the repo name, which keeps URLs short. When that name is already taken or reserved, the owner path is appended (`<repo>-<owner-path>`). The rare remaining clashes (cross-forge duplicates, `-` ambiguity) are resolved by first-deploy-binds plus a `name:` override in the repo config. Names are bound to the immutable repo ID, so renames don't change URLs.

## Considered Options

- **Always `<repo>-<owner-path>`** (`docs-acme.<base>`, the original default): it avoided most clashes up front, but it put the owner into every URL, even on servers with a single org. Replaced by the repo name, with the owner added only on a clash.
- **Repo name only, failing on clashes** (`docs.<base>`): rejected because every clash across owners and forges would need a manual `name:`.
- **GitHub-Pages-like paths** (`<owner>.<base>/<repo>/`): rejected because it needs a base path at build time and puts all of an owner's repos on one origin.
- **Single-level previews** (`pr-42--docs.<base>`): one `*.<base>` wildcard certificate would have covered everything. It was rejected in favour of the more readable multi-level form.

## Consequences

- Two-level preview hosts aren't covered by a `*.<base>` wildcard certificate. Each preview gets its own on-demand certificate, which counts against CA rate limits (see [ADR-0004](0004-tls-via-reverse-proxy-caddy.md)).
- Project names are capped at 63 characters (truncation + hash).
