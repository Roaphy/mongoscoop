# syntax=docker/dockerfile:1

# Copyright 2026 Ahmed Habeeb
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# Multi-stage image: the mongoscoop binary is static (CGO_ENABLED=0), and the
# runtime image carries mongosh because mongoscoop runs mongosh scripts.
FROM golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build
WORKDIR /src
COPY go.mod ./
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/mongoscoop ./cmd/mongoscoop

FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c
ARG MONGOSH_VERSION=2.5.0
# When MONGOSH_VERSION changes, update both checksums from
# https://downloads.mongodb.com/compass/mongosh.json before rebuilding.
ARG MONGOSH_SHA256_X64=d1dfc44f2b4de11c2b66994715c00bcf26eea0e29a763195c2420b262bf38f00
ARG MONGOSH_SHA256_ARM64=6b73cc51856b035362c366710184c011718915a0b48817722fca512f6ac4cbb4
RUN set -eux; \
    apt-get update; \
    apt-get install -y --no-install-recommends ca-certificates curl libstdc++6; \
    rm -rf /var/lib/apt/lists/*; \
    arch="$(dpkg --print-architecture)"; \
    case "$arch" in \
      amd64) mongosh_arch=x64; mongosh_sha256="${MONGOSH_SHA256_X64}" ;; \
      arm64) mongosh_arch=arm64; mongosh_sha256="${MONGOSH_SHA256_ARM64}" ;; \
      *) echo "unsupported architecture: $arch" >&2; exit 1 ;; \
    esac; \
    test -n "$mongosh_sha256"; \
    curl -fsSL "https://downloads.mongodb.com/compass/mongosh-${MONGOSH_VERSION}-linux-${mongosh_arch}.tgz" -o /tmp/mongosh.tgz; \
    echo "${mongosh_sha256}  /tmp/mongosh.tgz" | sha256sum -c -; \
    tar -xzf /tmp/mongosh.tgz -C /tmp; \
    install -m 0755 /tmp/mongosh-*/bin/mongosh /usr/local/bin/mongosh; \
    rm -rf /tmp/mongosh*; \
    /usr/local/bin/mongosh --version

RUN set -eux; \
    groupadd --system --gid 10001 mongoscoop; \
    useradd --system --uid 10001 --gid mongoscoop --home-dir /var/lib/mongoscoop --create-home --shell /usr/sbin/nologin mongoscoop; \
    install -d -m 0750 -o mongoscoop -g mongoscoop /etc/mongoscoop /var/lib/mongoscoop

COPY deploy/container-config.json /etc/mongoscoop/config.json
COPY deploy/docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
COPY --from=build /out/mongoscoop /usr/local/bin/mongoscoop
RUN chmod 0755 /usr/local/bin/docker-entrypoint.sh /usr/local/bin/mongoscoop \
    && chmod 0644 /etc/mongoscoop/config.json

USER mongoscoop
ENV MONGOSCOOP_HOME=/var/lib/mongoscoop
EXPOSE 8787 9091
VOLUME ["/var/lib/mongoscoop"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD curl -fsS http://127.0.0.1:9091/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
CMD ["gui", "--open=false", "--config", "/var/lib/mongoscoop/config.json"]
