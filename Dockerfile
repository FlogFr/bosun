# syntax=docker/dockerfile:1
# Bosun container image for linux/amd64 and linux/arm64.
#
# Spec: DIST-001, DIST-002, PERF-006
# Decision: ADR-0004 — Go cross-compiles on the build platform (no QEMU
# emulation, fast arm64 builds on x86 and the reverse); the runtime image is
# distroless/static: no shell, no package manager, a few MB.
#
#   docker build -t bosun .                 image for this machine
#   docker build --target test .            run the unit tests
#   make images                             both platforms (see Makefile)

ARG GO_VERSION=1.27

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION} AS deps
WORKDIR /src
COPY go.mod go.sum* ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

# Unit tests, run on the build platform. Debian-based image: -race needs cgo.
FROM deps AS test
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go test -race -count=1 ./...

FROM deps AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
COPY . .
# Decision: static binary (CGO_ENABLED=0), symbols stripped (-s -w) and paths
# trimmed: smaller image, reproducible across machines.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" \
      -o /out/bosun ./cmd/bosun

FROM gcr.io/distroless/static-debian13:nonroot
ARG VERSION=dev
LABEL org.opencontainers.image.title="bosun" \
      org.opencontainers.image.description="Authenticating, auditing gateway for the Kubernetes API" \
      org.opencontainers.image.source="https://github.com/FlogFr/bosun" \
      org.opencontainers.image.version="${VERSION}"
COPY --from=build /out/bosun /bosun
# Spec: DIST-002
# Decision: numeric UID (distroless "nonroot"), so that Kubernetes
# runAsNonRoot can verify it without resolving a user name.
USER 65532:65532
ENTRYPOINT ["/bosun"]
