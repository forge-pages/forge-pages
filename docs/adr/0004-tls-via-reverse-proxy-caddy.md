# TLS is the reverse proxy's job; Caddy on-demand TLS is the reference setup

The server speaks plain HTTP and never handles certificates. Custom domains and two-level preview hosts need certificates issued on demand, and Caddy is the mainstream proxy with that built in. Caddy asks an internal `/tls/ask` endpoint before issuing, so certificates are only issued for hosts that exist. That gives us automatic TLS without ACME code, certificate storage or DNS-provider integrations in forge-pages.

## Considered Options

- **Built-in ACME (certmagic)**: one fewer container, but it pulls certificate storage, renewals and DNS-01 providers into the server.
- **Proxy-agnostic only**: rejected because custom domains would require manual certificates on every other proxy.

## Consequences

- Operators using Traefik or nginx get wildcard-domain sites easily, but custom domains and previews need their own certificate strategy.
- Per-preview certificates count against Let's Encrypt limits. Caddy's ZeroSSL fallback and a dedicated registered domain mitigate this.
