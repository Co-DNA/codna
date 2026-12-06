# CoDNA container image.
#
# Named Containerfile rather than Dockerfile because it is an OCI build that
# works unchanged with podman, docker, buildah, or kaniko. Podman and buildah
# find this file by name; docker looks for Dockerfile and has to be told.
#
#   podman build -t codna:dev .
#   docker build -f Containerfile -t codna:dev .

# --- web ------------------------------------------------------------------
# The UI is built here rather than taken from the build context. A clean
# checkout -- which is what CI and the release workflow build from -- has only
# the placeholder in web/build, and an image built from it would start, pass
# its health check, and serve no UI at all.
#
# The bundle is the same for every target, so this stage runs on the
# builder's own platform instead of under emulation.
FROM --platform=$BUILDPLATFORM docker.io/library/node:22-alpine AS web

WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# --- build ------------------------------------------------------------------
# Native too: Go cross-compiles to the target, so an amd64 image builds at full
# speed on an arm64 laptop and the release's arm64 image without QEMU.
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27-alpine AS build

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src

# Dependencies first: this layer is cached until go.mod or go.sum changes, so
# ordinary source edits do not re-download the module graph.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# Whatever web/build held in the context is replaced by the fresh build.
RUN rm -rf web/build
COPY --from=web /web/build ./web/build

ARG VERSION=dev
ARG COMMIT=""
ARG BUILD_DATE=""

# CGO_ENABLED=0 produces a genuinely static binary, which is what allows the
# final stage to contain nothing but the binary itself.
# -trimpath keeps build paths out of the binary so builds are reproducible.
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build \
      -trimpath \
      -ldflags="-s -w \
        -X github.com/Co-DNA/codna/internal/version.Version=${VERSION} \
        -X github.com/Co-DNA/codna/internal/version.Commit=${COMMIT} \
        -X github.com/Co-DNA/codna/internal/version.BuildDate=${BUILD_DATE}" \
      -o /out/codna ./cmd/codna

# distroless has no shell, so the writable data directory has to be created
# here and copied in with ownership already set.
RUN mkdir -p /out/storage

# --- runtime ----------------------------------------------------------------
# distroless/static: ca-certificates and a nonroot user, no shell and no package
# manager. Nothing to exec into means very little to exploit. Swap for
# alpine:3 if you need a shell in the container to debug.
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/codna /usr/local/bin/codna
# The licence travels with the binary, as Apache-2.0 asks of a copy, and so do
# the notices of what it is built from: the Go modules, the web UI's packages,
# the typefaces and icons. The binary serves the same files at /licenses/.
COPY LICENSE NOTICE /usr/share/doc/codna/
COPY web/static/licenses/ /usr/share/doc/codna/licenses/

# Uploaded originals live here; mount a volume or a PVC over it.
# 65532 is the nonroot uid in the distroless image.
COPY --from=build --chown=65532:65532 /out/storage /var/lib/codna/storage

WORKDIR /var/lib/codna

USER 65532:65532
EXPOSE 8080

ENV CODNA_ADDR=":8080" \
    CODNA_STORAGE_PATH="/var/lib/codna/storage"

ENTRYPOINT ["/usr/local/bin/codna"]
CMD ["serve"]
