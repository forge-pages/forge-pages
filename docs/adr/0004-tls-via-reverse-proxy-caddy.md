# TLS is the reverse proxy's job; Caddy with a DNS-01 wildcard is the reference setup

The server speaks plain HTTP and never handles certificates. Sites and previews all live one level below the base domain ([ADR-0003](0003-hostname-scheme.md)), so one `*.<base>` wildcard certificate, obtained via the DNS-01 challenge, covers them. Custom domains aren't in the operator's DNS zone and need certificates issued on demand over HTTP-01. Caddy is the mainstream proxy with both built in. Before an on-demand issuance it asks an internal `/tls/ask` endpoint, so certificates are only issued for hosts that exist. That gives us automatic TLS without ACME code, certificate storage or DNS-provider integrations in forge-pages.

The reference stack ships its own Caddy image (`ghcr.io/forge-pages/caddy`), built with the [Porkbun DNS module](https://github.com/caddy-dns/porkbun). Operators with another DNS provider build Caddy with that provider's module and change the `tls` block of the Caddyfile.

## Considered Options

- **Built-in ACME (certmagic)**: one fewer container, but it pulls certificate storage, renewals and DNS-01 providers into the server.
- **Proxy-agnostic only**: rejected because custom domains would require manual certificates on every other proxy.
- **On-demand certificates for every host** (the original setup): needs no DNS-provider credentials, but every project and preview got its own certificate, which counted against Let's Encrypt limits.
- **Stock Caddy image built on the host**: rejected because every operator would need to build the image and keep the module pinned.

## Consequences

- One certificate for the base domain and its sites, independent of the number of projects and previews.
- Caddy needs API credentials for the base domain's DNS zone. They live only in the Caddy container.
- Operators using Traefik or nginx need a wildcard certificate for `<base>` and `*.<base>`, plus their own strategy for custom domains.
- The Caddy image is ours to keep current (Renovate bumps Caddy and the module; CI publishes the image).
