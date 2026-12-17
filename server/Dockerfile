# syntax=docker/dockerfile:1
# Server image: distroless static, nonroot, no shell. One Dockerfile for both ways of building it:
#
#   docker build -f server/Dockerfile .   from source (make image; compose-server.yml; CI self-test)
#   BINARY=prebuilt                       GoReleaser: copies <os>/<arch>/forge-pages-server from its context
#
# Build args (source builds): LDFLAGS (the Makefile passes the version flags), TAGS=devseed for dev and
# self-test images (never for releases).
ARG BINARY=source

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS source
ARG TARGETOS TARGETARCH
ARG TAGS=""
ARG LDFLAGS="-s -w"
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY libs/ libs/
COPY server/ server/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -tags "$TAGS" -ldflags "$LDFLAGS" -o /forge-pages-server ./server/cmd/forge-pages-server

FROM scratch AS prebuilt
ARG TARGETPLATFORM
COPY ${TARGETPLATFORM}/forge-pages-server /forge-pages-server

FROM ${BINARY} AS binary

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=binary --chmod=0755 /forge-pages-server /usr/local/bin/forge-pages-server
# WORKDIR creates /data owned by the image's user (nonroot, 65532), so a fresh volume is writable.
WORKDIR /data
WORKDIR /home/nonroot
VOLUME /data
# HTTP and HTTPS. The diagnostics listener (127.0.0.1:8081) stays private.
EXPOSE 8080 8443
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["forge-pages-server", "healthcheck"]
ENTRYPOINT ["forge-pages-server"]
