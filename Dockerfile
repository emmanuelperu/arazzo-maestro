# syntax=docker/dockerfile:1
#
# Multi-stage build producing a `FROM scratch` final image.
# A static `arazzo-maestro` binary, nothing else. No shell, no libc,
# no package manager: the smallest possible attack surface.
#
# Build with:
#   docker build --build-arg VERSION=<version> \
#     -t ghcr.io/emmanuelperu/arazzo-maestro:<version> .
#
# Release images are built by goreleaser from Dockerfile.release and
# signed with cosign; this Dockerfile is the local build path. Keep the
# builder tag in step with the `go` directive of go.mod; it is pinned by
# digest, and a literal tag (no ARG) lets Dependabot bump both.

# ---- builder ------------------------------------------------------------
FROM golang:1.26.11-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS builder

WORKDIR /src

# Pull modules first so the layer caches between source-only edits.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=0.0.1
ENV CGO_ENABLED=0 \
    GOFLAGS=-mod=readonly

RUN go build \
        -trimpath \
        -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/arazzo-maestro \
        ./cmd/arazzo-maestro

# ---- final image --------------------------------------------------------
FROM scratch

# OCI labels make the image self-describing on registries.
LABEL org.opencontainers.image.title="arazzo-maestro" \
      org.opencontainers.image.description="Lint, render and generate tests from Arazzo workflow specifications." \
      org.opencontainers.image.source="https://github.com/emmanuelperu/arazzo-maestro" \
      org.opencontainers.image.licenses="Apache-2.0"

COPY --from=builder /out/arazzo-maestro /arazzo-maestro

ENTRYPOINT ["/arazzo-maestro"]
