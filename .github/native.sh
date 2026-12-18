#!/usr/bin/env bash
# Run from the repository root with a fresh output directory.
set -euo pipefail
version=${1:?expected v1.X.Y}
out=${2:?expected output directory}
[[ $version =~ ^v1\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
mkdir -- "$out"
out=$(cd "$out" && pwd -P)
commit=$(git rev-parse HEAD)
built=$(date -u +%Y-%m-%dT%H:%M:%SZ)
for arch in amd64 arm64; do
  name="micro-$version-linux-$arch"
  docker buildx build --platform "linux/$arch" -f .github/native.Dockerfile \
    --build-arg VERSION="$version" --build-arg COMMIT="$commit" --build-arg BUILD_DATE="$built" \
    --output "type=tar,dest=$out/$name.tar" .
  tar -tf "$out/$name.tar" third_party_licenses/modules.txt third_party_licenses/go/LICENSE \
    third_party_licenses/native/LGPL-2.1 >/dev/null
  gzip -n "$out/$name.tar"
done
(cd "$out" && sha256sum micro-*.tar.gz > SHA256SUMS && sha256sum -c SHA256SUMS)
