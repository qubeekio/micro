FROM golang:1.27.5-alpine3.25 AS builder

# Build natively against the same musl and libvips release as the runtime.
RUN apk add --no-cache gcc musl-dev make pkgconf vips-dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN make build && sh .github/licenses.sh /licenses

FROM debian:trixie-slim AS terms

FROM alpine:3.25 AS musl-notice
RUN wget -O /musl.tar.gz https://distfiles.alpinelinux.org/distfiles/v3.25/musl-1.2.6.tar.gz \
    && echo 'd585fd3b613c66151fc3249e8ed44f77020cb5e6c1e635a616d3f9f82460512a  /musl.tar.gz' | sha256sum -c - \
    && tar -xzOf /musl.tar.gz musl-1.2.6/COPYRIGHT > /musl-COPYRIGHT && test -s /musl-COPYRIGHT

# Install only runtime dependencies. Retain the APK database for scanners.
FROM alpine:3.25 AS runtime
RUN apk --root /rootfs --initdb --keys-dir /etc/apk/keys --repositories-file /etc/apk/repositories \
        add --no-cache --no-scripts alpine-release ca-certificates-bundle vips vips-heif vips-jxl '!busybox' \
    && mkdir -p /rootfs/data /rootfs/config /rootfs/tmp /rootfs/usr/share/doc/micro \
    && chmod 1777 /rootfs/tmp && chown 1000:1000 /rootfs/data \
    && echo 'appuser:x:1000:1000:Micro:/data:/sbin/nologin' > /rootfs/etc/passwd \
    && echo 'appuser:x:1000:' > /rootfs/etc/group \
    && apk --root /rootfs query --from installed --all-matches --format json \
        --fields name,version,arch,origin,license,url,commit '*' > /rootfs/usr/share/doc/micro/alpine-packages.json \
    && grep -q '"vips"' /rootfs/usr/share/doc/micro/alpine-packages.json \
    && test -s /rootfs/lib/apk/db/installed && test ! -e /rootfs/bin/busybox

FROM scratch
ARG VERSION=dev
ARG COMMIT=unknown
LABEL org.opencontainers.image.source="https://github.com/qubeekio/micro" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}"

COPY --from=runtime /rootfs/ /
COPY --from=builder /src/micro /usr/local/bin/micro
COPY LICENSE NOTICE THIRD_PARTY_NOTICES.md /usr/share/doc/micro/
COPY --from=builder /licenses/ /usr/share/doc/micro/third_party_licenses/
COPY --from=terms /usr/share/common-licenses/GPL-2 /usr/share/common-licenses/LGPL-2.1 /usr/share/doc/micro/third_party_licenses/native/
COPY --from=musl-notice /musl-COPYRIGHT /usr/share/doc/micro/third_party_licenses/native/
# A container has its own loopback. Keep host publishing on 127.0.0.1.
ENV APP_SCHEMA_DIR=/config APP_DATA_DIR=/data \
    APP_PUBLIC_ADDR=:8080 APP_MANAGE_ADDR=:8081 APP_MCP_ADDR=:8082
USER appuser
EXPOSE 8080 8081 8082
ENTRYPOINT ["/usr/local/bin/micro"]
CMD ["serve"]
