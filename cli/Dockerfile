# syntax=docker/dockerfile:1
# CI image: Alpine with sh, git and CA certs, so GitLab jobs can run `script:`. Build from the
# repository root:
#   docker build -f cli/Dockerfile .

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
ARG DATE=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY libs/ libs/
COPY cli/ cli/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w \
        -X github.com/forge-pages/forge-pages/libs/version.Version=$VERSION \
        -X github.com/forge-pages/forge-pages/libs/version.Commit=$COMMIT \
        -X github.com/forge-pages/forge-pages/libs/version.Date=$DATE" \
      -o /out/forge-pages ./cli/cmd/forge-pages

FROM alpine:3.22
RUN apk add --no-cache ca-certificates git
COPY --from=build /out/forge-pages /usr/local/bin/forge-pages
RUN ln -s forge-pages /usr/local/bin/git-pages && ln -s forge-pages /usr/local/bin/fp
ENTRYPOINT []
CMD ["forge-pages", "--help"]
