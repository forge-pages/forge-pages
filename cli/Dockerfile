# syntax=docker/dockerfile:1
# CI image: Alpine with sh, git and CA certs, so GitLab jobs can run `script:`. One Dockerfile for both
# ways of building it:
#
#   docker build -f cli/Dockerfile .   from source (make image; compose-server.yml)
#   BINARY=prebuilt                    GoReleaser: copies <os>/<arch>/forge-pages from its context
#
# Build args (source builds): LDFLAGS (the Makefile passes the version flags).
ARG BINARY=source

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS source
ARG TARGETOS TARGETARCH
ARG LDFLAGS="-s -w"
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY libs/ libs/
COPY cli/ cli/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "$LDFLAGS" -o /forge-pages ./cli/cmd/forge-pages

FROM scratch AS prebuilt
ARG TARGETPLATFORM
COPY ${TARGETPLATFORM}/forge-pages /forge-pages

FROM ${BINARY} AS binary

FROM alpine:3.22
RUN apk add --no-cache ca-certificates git
COPY --from=binary --chmod=0755 /forge-pages /usr/local/bin/forge-pages
RUN ln -s forge-pages /usr/local/bin/git-pages && ln -s forge-pages /usr/local/bin/fp
ENTRYPOINT []
CMD ["forge-pages", "--help"]
