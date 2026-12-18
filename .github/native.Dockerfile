# Build on the target architecture. SQLite and libvips both require cgo.
FROM golang:1.27.5-trixie AS build
RUN apt-get update && apt-get install -y --no-install-recommends libvips-dev pkg-config make
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION
ARG COMMIT
ARG BUILD_DATE
RUN --mount=type=cache,target=/root/.cache/go-build make build && sh .github/licenses.sh /licenses

# Verify dynamic linking without the compiler or development headers.
FROM debian:trixie-slim AS check
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates libvips42t64
COPY --from=build /src/micro /usr/local/bin/micro
ARG VERSION
USER 65534:65534
RUN --network=none test "$(micro --version)" = "micro version $VERSION" \
    && cd "$(mktemp -d)" && micro init && micro validate

FROM scratch
COPY --from=check /usr/local/bin/micro /micro
COPY LICENSE NOTICE THIRD_PARTY_NOTICES.md /
COPY --from=build /licenses/ /third_party_licenses/
COPY --from=build /usr/share/common-licenses/LGPL-2.1 /third_party_licenses/native/
