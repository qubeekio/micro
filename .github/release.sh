#!/usr/bin/env bash
set -euo pipefail

repo=repos/qubeekio/micro
package=orgs/qubeekio/packages/container/micro
registry=ghcr.io/qubeekio/micro
[[ $GITHUB_EVENT_NAME == push && $GITHUB_REPOSITORY == qubeekio/micro ]]
[[ $GITHUB_REF == "refs/tags/$GITHUB_REF_NAME" && $GITHUB_REF_NAME =~ ^v1\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
[[ $GITHUB_SHA == "$(git rev-parse HEAD)" ]]
version=${GITHUB_REF_NAME#v}
[[ "$IMAGE" == "$registry:$version" ]]

# Actions expression comparisons ignore case. Only the exact string true opts in.
case ${MICRO_PUBLIC_RELEASES:-} in
  ''|false) visibility=private ;;
  true) visibility=public ;;
  *) echo 'Invalid MICRO_PUBLIC_RELEASES setting' >&2; exit 1 ;;
esac
jq -e --arg visibility "$visibility" '
  .created == true and .deleted == false and .forced == false and
  .repository.private == ($visibility == "private")
' "$GITHUB_EVENT_PATH" >/dev/null

check_target() {
  # Never trust a stale event or a cached branch tip on a rerun.
  local tip target
  # The private plan lacks rulesets. Public releases require branch protection.
  tip=$(gh api "$repo/branches/1.x" | jq -ser --arg expected "$visibility" '
    select(length == 1) | .[0] | select(.name == "1.x" and ($expected == "private" or .protected == true)) |
    .commit.sha | select(test("^[0-9a-f]{40}$"))')
  git merge-base --is-ancestor "$GITHUB_SHA" "$tip"
  gh api "$repo/commits/refs%2Ftags%2F$GITHUB_REF_NAME" | jq -se --arg sha "$GITHUB_SHA" '
    length == 1 and .[0].sha == $sha' >/dev/null
  for target in "$repo" "$package"; do
    gh api "$target" | jq -se --arg expected "$visibility" '
      length == 1 and .[0].visibility == $expected' >/dev/null || {
      echo "Cannot confirm $expected visibility for $target" >&2
      exit 1
    }
  done
}

# Query the registry itself: a failed lookup is NOT evidence the tag is free.
manifest_digest() {
  local token status body="$RUNNER_TEMP/manifest.json"
  token=$(curl -fsS -u "$GITHUB_ACTOR:$GH_TOKEN" \
    'https://ghcr.io/token?service=ghcr.io&scope=repository:qubeekio/micro:pull' | jq -er '.token | select(type == "string" and length > 0)') || return 1
  status=$(curl -sS -o "$body" -w '%{http_code}' -H "Authorization: Bearer $token" \
    -H 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json' \
    "https://ghcr.io/v2/qubeekio/micro/manifests/$version") || return 1
  case "$status" in
    200) sha256sum "$body" | awk '{print "sha256:" $1}' ;;
    404) jq -se 'length == 1 and [.[0].errors[].code] == ["MANIFEST_UNKNOWN"]' "$body" >/dev/null ;;
    *) echo "Registry lookup failed: HTTP $status" >&2; return 1 ;;
  esac
}

check_release() {
  check_target
  # Include drafts, which a lookup by tag alone can miss.
  gh api --paginate --slurp "$repo/releases?per_page=100" | jq -e --arg tag "$GITHUB_REF_NAME" '
    length > 0 and all(.[]; type == "array" and all(.[]; (.tag_name | type) == "string" and .tag_name != $tag))
  ' >/dev/null || { echo 'Release exists or release lookup failed' >&2; exit 1; }
}

check_assets() (
  [[ ! -L $RUNNER_TEMP/native ]]
  cd "$RUNNER_TEMP/native"
  files=(*)
  [[ ${#files[@]} == 3 ]]
  for file in SHA256SUMS "micro-${GITHUB_REF_NAME}-linux-amd64.tar.gz" "micro-${GITHUB_REF_NAME}-linux-arm64.tar.gz"; do
    [[ -f $file && -s $file && ! -L $file ]]
  done
  sha256sum micro-*.tar.gz | cmp - SHA256SUMS
)

verify_image() {
  local arch=$1 image=$2
  docker inspect "$image" | jq -e --arg arch "$arch" --arg sha "$GITHUB_SHA" --arg tag "$GITHUB_REF_NAME" --arg run "$GITHUB_RUN_ID" '
    length == 1 and .[0].Os == "linux" and .[0].Architecture == $arch and
    (.[0].Config.Labels | .["org.opencontainers.image.revision"] == $sha and
      .["org.opencontainers.image.version"] == $tag and .["io.qubeek.release-run"] == $run)
  ' >/dev/null
  docker run --rm --pull=never --platform "linux/$arch" "$image" --version | grep -F "$GITHUB_REF_NAME"
  docker run --rm --pull=never --platform "linux/$arch" -v "$PWD/examples/collections:/config:ro" "$image" validate
}

check_assets
check_release
digest=$(manifest_digest)
sources=()
if [[ -n $digest ]]; then
  # Never retag an existing version. Both children must belong to this run.
  [[ "$GITHUB_RUN_ATTEMPT" -gt 1 ]]
else
  # Scan both local exports before the first write. Do not rebuild after scanning.
  for arch in amd64 arm64; do
    layout="$RUNNER_TEMP/oci-$arch"
    child=$(jq -er '.manifests | select(length == 1) | .[0] |
      select(.mediaType == "application/vnd.oci.image.manifest.v1+json") | .digest' "$layout/index.json")
    [[ $child =~ ^sha256:[0-9a-f]{64}$ ]]
    sources+=("$registry@$child")
    skopeo copy "oci:$layout" "docker-daemon:micro:release-$arch"
    verify_image "$arch" "micro:release-$arch"
    env -u GH_TOKEN bash .github/scan-image.sh "micro:release-$arch"
  done
fi

printf '%s' "$GH_TOKEN" | docker login ghcr.io -u "$GITHUB_ACTOR" --password-stdin
trap 'docker logout ghcr.io' EXIT
if [[ -z $digest ]]; then
  i=0
  for arch in amd64 arm64; do
    check_target
    skopeo copy --preserve-digests "oci:$RUNNER_TEMP/oci-$arch" "docker://${sources[i++]}"
  done
  check_release
  current=$(manifest_digest)
  [[ -z $current ]]
  docker buildx imagetools create --tag "$IMAGE" "${sources[@]}"
  digest=$(manifest_digest)
  [[ -n $digest ]]
fi

# Require exactly the two expected platforms, then pull by immutable child digest.
index="$RUNNER_TEMP/manifest.json"
jq -se 'length == 1 and (.[0] | .schemaVersion == 2 and
  (.mediaType == "application/vnd.oci.image.index.v1+json" or .mediaType == "application/vnd.docker.distribution.manifest.list.v2+json") and
  all(.manifests[]; .mediaType == "application/vnd.oci.image.manifest.v1+json" or .mediaType == "application/vnd.docker.distribution.manifest.v2+json") and
  ([.manifests[] | .platform.os + "/" + .platform.architecture] | sort) == ["linux/amd64", "linux/arm64"] and
  ([.manifests[].digest] | unique | length) == 2)' "$index" >/dev/null
i=0
for arch in amd64 arm64; do
  child=$(jq -er --arg arch "$arch" '.manifests[] | select(.platform.architecture == $arch) | .digest' "$index")
  [[ $child =~ ^sha256:[0-9a-f]{64}$ ]]
  ref="$registry@$child"
  if [[ ${#sources[@]} -gt 0 ]]; then
    [[ $ref == "${sources[i++]}" ]]
  fi
  docker pull --platform "linux/$arch" "$ref"
  verify_image "$arch" "$ref"
  if [[ "$GITHUB_RUN_ATTEMPT" -gt 1 ]]; then
    # A fresh rebuild is not proof the previously pushed digest is safe.
    env -u GH_TOKEN bash .github/scan-image.sh "$ref"
  fi
done
check_assets
check_release
[[ $(manifest_digest) == "$digest" ]]
printf 'Linux amd64 and arm64 container: %s\n\nPinned image: %s@%s\n' "$IMAGE" "$registry" "$digest" > "$RUNNER_TEMP/notes.md"
gh release create "$GITHUB_REF_NAME" --verify-tag --title "Micro $GITHUB_REF_NAME" \
  --notes-file "$RUNNER_TEMP/notes.md" --generate-notes "$RUNNER_TEMP"/native/*
