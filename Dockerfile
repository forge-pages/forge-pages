# syntax=docker/dockerfile:1
# Server image: distroless static, nonroot, no shell.
# Build args: TAGS=devseed for dev / self-test images (never for releases).

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
ARG TAGS=""
ARG VERSION=dev
ARG COMMIT=unknown
ARG DATE=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -tags "$TAGS" \
      -ldflags "-s -w \
        -X github.com/forge-pages/forge-pages/internal/version.Version=$VERSION \
        -X github.com/forge-pages/forge-pages/internal/version.Commit=$COMMIT \
        -X github.com/forge-pages/forge-pages/internal/version.Date=$DATE" \
      -o /out/bin/forge-pages ./cmd/forge-pages \
 && ln -s forge-pages /out/bin/git-pages \
 && ln -s forge-pages /out/bin/fp \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/bin/ /usr/local/bin/
COPY --from=build --chown=nonroot:nonroot /out/data /data
VOLUME /data
EXPOSE 8080 8081
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["forge-pages", "healthcheck"]
ENTRYPOINT ["forge-pages"]
CMD ["server"]
