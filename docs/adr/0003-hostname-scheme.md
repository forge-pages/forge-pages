# Hostnames: `<project>.<base>` for production, `pr-<n>--<project>.<base>` for previews

Each project gets its own hostname `<project name>.<base domain>`, and each preview a sibling hostname `pr-<n>--<project name>.<base domain>`. Subdomain-per-site gives every site and preview its own origin (isolation for untrusted PR content) and lets sites use absolute paths without a base-path setting. Keeping every site one level below the base domain means a single `*.<base>` wildcard certificate covers all of them ([ADR-0004](0004-tls-via-reverse-proxy-caddy.md)). The project name defaults to the repo name, which keeps URLs short. When that name is already taken or reserved, the owner path is appended (`<repo>-<owner-path>`). The rare remaining clashes (cross-forge duplicates, `-` ambiguity) are resolved by first-deploy-binds plus a `name:` override in the repo config. Names are bound to the immutable repo ID, so renames don't change URLs.

## Considered Options

- **Always `<repo>-<owner-path>`** (`docs-acme.<base>`, the original default): it avoided most clashes up front, but it put the owner into every URL, even on servers with a single org. Replaced by the repo name, with the owner added only on a clash.
- **Repo name only, failing on clashes** (`docs.<base>`): rejected because every clash across owners and forges would need a manual `name:`.
- **GitHub-Pages-like paths** (`<owner>.<base>/<repo>/`): rejected because it needs a base path at build time and puts all of an owner's repos on one origin.
- **Two-level previews** (`pr-42.docs.<base>`, the original scheme): more readable, but a `*.<base>` wildcard doesn't cover them, so every preview needed its own on-demand certificate and counted against CA rate limits. Per-project wildcards (`*.docs.<base>`) would have kept the URLs, but issuing them on demand needs the server to manage the proxy's certificate configuration. Replaced by single-level previews.
- **Single-dash previews** (`pr-42-docs.<base>`): rejected because the double dash reads as a separator between the preview and the project name.

## Consequences

- One `*.<base>` wildcard certificate covers the base domain's sites, production and previews alike.
- Project names starting with `pr-<digits>--` are reserved, since they would collide with preview hosts.
- Project names are capped at 48 characters (truncation + hash), so that `pr-<n>--<name>` with a PR number of up to 10 digits stays within the 63-character DNS label limit.
