# oriel: read-only project window for Beads projects.
#
# Build:
#   docker build -t oriel .
#   docker buildx build --platform linux/arm64 -t oriel .
#
# The runtime image contains both `oriel` and a Linux `bd` binary. The project
# mount must stay read-write: bd opens lock files under `.beads/` even with
# `--readonly`. oriel only ever invokes `bd --readonly` and has no write
# endpoints.

# --- Stage 1: download the Linux bd binary ---------------------------------
FROM debian:bookworm-slim AS bd

ARG BD_VERSION=1.3.4
# TARGETARCH is provided by BuildKit (amd64 / arm64).
ARG TARGETARCH

RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl \
 && rm -rf /var/lib/apt/lists/*

# Release asset naming: beads_<version>_linux_<arch>.tar.gz (verified for
# 1.3.4: linux_amd64 and linux_arm64). The archive contains `bd`.
RUN set -eux; \
    arch="${TARGETARCH:-$(dpkg --print-architecture)}"; \
    url="https://github.com/gastownhall/beads/releases/download/v${BD_VERSION}/beads_${BD_VERSION}_linux_${arch}.tar.gz"; \
    curl -fsSL -o /tmp/beads.tar.gz "$url"; \
    mkdir -p /tmp/beads; \
    tar -xzf /tmp/beads.tar.gz -C /tmp/beads; \
    bin="$(find /tmp/beads -type f -name bd | head -n 1)"; \
    test -n "$bin"; \
    install -m 0755 "$bin" /usr/local/bin/bd; \
    rm -rf /tmp/beads /tmp/beads.tar.gz

# --- Stage 2: build oriel ---------------------------------------------------
FROM golang:1.24-bookworm AS build

WORKDIR /src

COPY . .
RUN CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/oriel ./cmd/oriel

# --- Stage 3: runtime -------------------------------------------------------
FROM debian:bookworm-slim

# UID/GID of the unprivileged container user. Override with --build-arg to
# match the owner of the bind-mounted projects on a Linux host (on Docker
# Desktop for macOS ownership is remapped, so the default is fine).
ARG APP_UID=1000
ARG APP_GID=1000

RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --gid "${APP_GID}" oriel \
 && useradd --uid "${APP_UID}" --gid "${APP_GID}" --create-home --shell /usr/sbin/nologin oriel \
 && mkdir -p /data /config \
 && chown "${APP_UID}:${APP_GID}" /data /config

COPY --from=bd /usr/local/bin/bd /usr/local/bin/bd
COPY --from=build /out/oriel /usr/local/bin/oriel

# XDG_CONFIG_HOME=/config lets the castle switcher find
# /config/gatehouse/tools.json (mounted read-only by compose.yaml) and an
# optional /config/oriel/config.json.
ENV ORIEL_ROOTS=/projects \
    ORIEL_STATE_DIR=/data \
    XDG_CONFIG_HOME=/config \
    HOME=/home/oriel

WORKDIR /home/oriel
USER oriel

VOLUME ["/data"]
EXPOSE 4139

ENTRYPOINT ["oriel"]
CMD ["serve", "--host", "0.0.0.0", "--port", "4139"]
