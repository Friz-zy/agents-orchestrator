# syntax=docker/dockerfile:1.7@sha256:a57df69d0ea827fb7266491f2813635de6f17269be881f696fbfdf2d83dda33e

# -----------------------------------------------------------------------------
# Build
# -----------------------------------------------------------------------------
FROM docker.io/library/golang:1.25-bookworm@sha256:3b4a11519ad929d1e1d261a12cff056f0c85b735253d7d861346b9c6f8b36437 AS build

WORKDIR /src

COPY go.mod go.sum ./

RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG MAIN_PACKAGE=./cmd/agents

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 \
    GOOS="${TARGETOS}" \
    GOARCH="${TARGETARCH}" \
    go build \
      -trimpath \
      -ldflags="-s -w" \
      -o /out/agents \
      "${MAIN_PACKAGE}"


# -----------------------------------------------------------------------------
# Production
# -----------------------------------------------------------------------------
FROM quay.io/podman/stable:v5.7.1-immutable@sha256:2c5155a0516a5fa5ae8ee277514c7d3e96dcdfc6b7ed7a41506ea185733767be AS production

USER root

COPY --from=build --chown=podman:podman /out/agents /usr/local/bin/agents
COPY --chmod=0755 scripts/entrypoint-agents.sh /usr/local/bin/entrypoint-agents.sh

# The generated v1 config keeps the Docker-compatible runner name for
# portability.  In this image that name must stay local: map it to the
# image-local rootless Podman CLI instead of depending on a host socket.
RUN cat > /usr/local/bin/docker <<'EOF'
#!/bin/sh
set -eu

if [ -n "${DOCKER_HOST:-}" ] || [ -n "${CONTAINER_HOST:-}" ]; then
    printf '%s\n' 'external container runtime hosts are disabled; use nested Podman' >&2
    exit 78
fi

exec podman "$@"
EOF
RUN chmod 0755 /usr/local/bin/docker

RUN mkdir -p \
      /data \
      /workspace \
      /home/podman/.cache \
      /home/podman/.local/share/containers \
    && chown -R podman:podman \
      /data \
      /workspace \
      /home/podman

ENV HOME=/home/podman \
    XDG_CONFIG_HOME=/home/podman/.config \
    XDG_CACHE_HOME=/home/podman/.cache \
    XDG_DATA_HOME=/home/podman/.local/share \
    ORCHESTRATOR_DATA_DIR=/data \
    ORCHESTRATOR_PORT=8080

WORKDIR /workspace

USER podman

VOLUME ["/data"]

EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/entrypoint-agents.sh"]
