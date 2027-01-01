# syntax=docker/dockerfile:1.7
# A Docker of its own for the tests on the real stack (test/isolated/run.sh),
# with what they need: Go, Node.js and the Chromium of Playwright.
# Test infrastructure only; never published. It runs as root: dockerd does.
# 28.0.4 is the version of the CI's runners, and the oldest Marineris accepts:
# some failures only show on one. Dependabot leaves it alone.
ARG DOCKER=28
FROM docker:28.0.4-dind@sha256:4de6a5668da5d138bf9c18b29d2702e43c8773daee085087ba4fac61a6d34b7f AS docker-28
FROM docker:29-dind@sha256:2e5afaf0dca61bfd7da2939d4d446772b9fdcd2f9da0d18a4613d4a454dfb30c AS docker-29
FROM docker-${DOCKER} AS docker

FROM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS go

FROM node:26-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl git iproute2 iptables kmod procps \
    && rm -rf /var/lib/apt/lists/*
COPY --from=docker /usr/local/bin/ /usr/local/bin/
COPY --from=docker /usr/local/libexec/docker/ /usr/local/libexec/docker/
COPY --from=go /usr/local/go/ /usr/local/go/
ENV PLAYWRIGHT_BROWSERS_PATH=/opt/browsers
WORKDIR /opt/playwright
COPY test/e2e/package.json test/e2e/package-lock.json ./
RUN npm ci --no-audit --no-fund \
    && npx playwright install --with-deps --only-shell chromium \
    && rm -rf node_modules /var/lib/apt/lists/*
# Old builds are deleted beyond this size: they once took 104 GB.
RUN mkdir -p /etc/docker \
    && echo '{"builder": {"gc": {"enabled": true, "defaultKeepStorage": "10GB"}}}' > /etc/docker/daemon.json
# The containers' user must be able to enter the home folder.
ENV HOME=/home/tests \
    PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    GOTOOLCHAIN=local GOFLAGS=-buildvcs=false CGO_ENABLED=0 \
    GOCACHE=/cache/go-build GOMODCACHE=/cache/go-mod npm_config_cache=/cache/npm
RUN mkdir -p /home/tests /work
WORKDIR /work
VOLUME /var/lib/docker
# Docker starts again when a test stops it (restartDocker, test/integration), and the
# test goes on. One that was killed leaves its process files, which would stop the next.
CMD ["dind", "sh", "-c", "trap 'kill $d; wait $d; exit' TERM INT; while :; do rm -f /run/docker.pid /run/docker/containerd/containerd.pid; dockerd & d=$!; wait $d; sleep 1; done"]
