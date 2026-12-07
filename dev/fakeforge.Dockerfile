# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY dev/fakeforge/ dev/fakeforge/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -o /out/fakeforge ./dev/fakeforge/cmd/fakeforge

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/fakeforge /usr/local/bin/fakeforge
EXPOSE 9000
ENTRYPOINT ["fakeforge"]
