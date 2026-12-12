# yoro — builder image: Go toolchain plus a build entrypoint. No source is
# baked in; mount the repository and an output directory at run time.
#
# Build the image:
#   docker build -t yoro-builder .
#
# Compile (source read-only, the binary lands in ./dist/yoro):
#   mkdir -p dist
#   docker run --rm \
#     -v "$PWD:/src:ro" \
#     -v "$PWD/dist:/out" \
#     yoro-builder
#

ARG GO_VERSION=1.27

FROM golang:${GO_VERSION}-alpine

# git: version stamping from the mounted checkout; make: lint/test targets
# when overriding the entrypoint; ca-certificates: module downloads over TLS.
RUN apk add --no-cache git make ca-certificates \
    && adduser -D -h /home/builder builder

COPY scripts/docker-build.sh /usr/local/bin/docker-build

USER builder
WORKDIR /src
ENV SRC=/src OUT=/out
ENTRYPOINT ["/usr/local/bin/docker-build"]
