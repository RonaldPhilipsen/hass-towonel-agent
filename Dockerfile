# syntax=docker/dockerfile:1
# Three programs and no operating system: the app (cmd/app) starts the Towonel
# agent and Caddy.
#
# RUN is only in the stage build, which uses the architecture of the builder.
# So buildx makes the image for each architecture without emulation.
FROM git.ow-ops.eu/towonel/towonel-agent:1.16.0@sha256:66b82df2a9453df42c256eacda5b9633977fcd2237191da447e9deffb4a7a07c AS towonel
FROM docker.io/library/caddy:2.11.9@sha256:ba5419d52b77fc3e52d78418342ed27f009d9d36dbae790d12a5dfbbde1b4ab7 AS caddy

FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG TARGETARCH
WORKDIR /src
COPY go.mod ./
COPY cmd/app cmd/app
RUN mkdir /out && CGO_ENABLED=0 GOARCH="${TARGETARCH}" go build -trimpath -ldflags="-s -w" -o /out/app ./cmd/app
# The agent is not a static program. It needs glibc, which its image has in /lib
# and, on amd64, in /lib64.
COPY --from=towonel / /agent
RUN cp -a /agent/lib* /out/

FROM scratch
COPY --from=towonel /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=towonel /etc/nsswitch.conf /etc/
COPY --from=build /out/ /
COPY --from=towonel /usr/local/bin/towonel-agent /bin/
COPY --from=caddy /usr/bin/caddy /bin/
COPY Caddyfile /etc/caddy/Caddyfile
ENV PATH=/bin

# Both programs must accept connections. A server that is down does not make the
# app unhealthy, because the agent connects again by itself.
HEALTHCHECK --interval=30s --timeout=10s --start-period=30s --retries=3 CMD ["/app", "healthcheck"]

ENTRYPOINT ["/app"]

ARG VERSION=0.0.0
LABEL \
    io.hass.type="app" \
    io.hass.version="${VERSION}" \
    org.opencontainers.image.title="Towonel agent for Home Assistant" \
    org.opencontainers.image.description="Home Assistant app that runs a Towonel agent, so Home Assistant is reachable from the internet through your own server" \
    org.opencontainers.image.source="https://github.com/RonaldPhilipsen/hass-towonel-agent" \
    org.opencontainers.image.licenses="MIT" \
    org.opencontainers.image.version="${VERSION}"
