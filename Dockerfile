# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:20-bookworm-slim AS ui-builder
ENV NODE_OPTIONS=--max-old-space-size=6144
WORKDIR /src/ui
COPY ui/ ./
COPY doc/template/ /src/doc/template/
# build-only verifies the generated Embed SDK against its canonical source.
COPY tools/channel-app/ /src/tools/channel-app/
COPY api/embed/ /src/api/embed/
RUN --mount=type=cache,target=/root/.cache/yarn \
  if [ -f dist/index.html ]; then echo "Using prebuilt ui/dist from build context"; else corepack enable && yarn install --network-timeout 600000 && yarn build-only; fi

FROM --platform=$BUILDPLATFORM golang:1.26.11-bookworm AS go-builder
WORKDIR /src

ENV GOMODCACHE=/go/pkg/mod \
  GOCACHE=/root/.cache/go-build \
  GOTOOLCHAIN=local

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
  --mount=type=cache,target=/root/.cache/go-build \
  test "$(go env GOVERSION)" = "go$(awk '$1 == "go" { print $2; exit }' go.mod)" && \
  go mod download

COPY . ./
COPY --from=ui-builder /src/ui/dist ./ui/dist

ARG TARGETOS
ARG TARGETARCH
ARG BUILD_VERSION
RUN --mount=type=cache,target=/go/pkg/mod \
  --mount=type=cache,target=/root/.cache/go-build \
  test -n "${TARGETOS}" && test -n "${TARGETARCH}" && \
  CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -o /out/sealchat-server -trimpath -buildvcs=false -ldflags "-s -w -X sealchat/utils.BuildVersion=${BUILD_VERSION}" .

FROM --platform=$BUILDPLATFORM alpine:3.20 AS webp-assets
ARG TARGETARCH
WORKDIR /src
COPY bin/ ./bin/
RUN set -eux; \
  test -n "${TARGETARCH}"; \
  case "${TARGETARCH}" in \
    amd64) WEBP_DIR="linux-x64" ;; \
    arm64) WEBP_DIR="linux-arm64" ;; \
    *) echo "unsupported TARGETARCH=${TARGETARCH}"; exit 1 ;; \
  esac; \
  mkdir -p /out/bin/"${WEBP_DIR}"; \
  install -m 0755 ./bin/"${WEBP_DIR}"/cwebp /out/bin/"${WEBP_DIR}"/cwebp; \
  install -m 0755 ./bin/"${WEBP_DIR}"/gif2webp /out/bin/"${WEBP_DIR}"/gif2webp; \
  install -m 0755 ./bin/"${WEBP_DIR}"/dwebp /out/bin/"${WEBP_DIR}"/dwebp; \
  mkdir -p /out/bin/cjpeg/"${WEBP_DIR}"; \
  install -m 0755 ./bin/cjpeg/"${WEBP_DIR}"/cjpeg /out/bin/cjpeg/"${WEBP_DIR}"/cjpeg; \
  cp ./bin/cjpeg/LICENSE.md /out/bin/cjpeg/LICENSE.md; \
  cp ./bin/LICENSE /out/LICENSE; \
  test -x /out/bin/"${WEBP_DIR}"/cwebp; \
  test -x /out/bin/"${WEBP_DIR}"/gif2webp; \
  test -x /out/bin/"${WEBP_DIR}"/dwebp; \
  test -x /out/bin/cjpeg/"${WEBP_DIR}"/cjpeg

FROM alpine:3.20
ARG TARGETARCH
RUN apk add --no-cache ca-certificates tzdata wget ffmpeg && update-ca-certificates
WORKDIR /app
ARG TARGETARCH

COPY --from=go-builder /out/sealchat-server /app/sealchat-server
COPY --from=go-builder /src/builtin /app/builtin
COPY --from=webp-assets /out/bin /app/bin
COPY --from=webp-assets /out/LICENSE /app/LICENSE
RUN set -eux; \
  test -n "${TARGETARCH}"; \
  case "${TARGETARCH}" in \
    amd64) WEBP_DIR="linux-x64" ;; \
    arm64) WEBP_DIR="linux-arm64" ;; \
    *) echo "unsupported TARGETARCH=${TARGETARCH}"; exit 1 ;; \
  esac; \
  chmod +x /app/bin/"${WEBP_DIR}"/cwebp /app/bin/"${WEBP_DIR}"/gif2webp /app/bin/"${WEBP_DIR}"/dwebp /app/bin/cjpeg/"${WEBP_DIR}"/cjpeg

EXPOSE 3212
ENTRYPOINT ["/app/sealchat-server"]
