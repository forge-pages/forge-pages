# Caddy with the Porkbun DNS module, for the DNS-01 wildcard certificate of the base domain.
# Published as ghcr.io/forge-pages/caddy:<CADDY_VERSION>-porkbun-<CADDY_PORKBUN_VERSION> by
# .github/workflows/caddy.yml; both versions are pinned in ../versions.env. Local build:
#   docker build --build-arg CADDY_VERSION=2.10.0 --build-arg CADDY_PORKBUN_VERSION=v0.3.1 infrastructure/caddy
ARG CADDY_VERSION

# Cross-compiles on the build platform instead of emulating the target.
FROM --platform=$BUILDPLATFORM caddy:${CADDY_VERSION}-builder AS builder
ARG CADDY_PORKBUN_VERSION TARGETOS TARGETARCH
RUN test -n "$CADDY_PORKBUN_VERSION" && \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    xcaddy build --output /usr/bin/caddy --with "github.com/caddy-dns/porkbun@${CADDY_PORKBUN_VERSION}"

FROM caddy:${CADDY_VERSION}
COPY --from=builder /usr/bin/caddy /usr/bin/caddy
