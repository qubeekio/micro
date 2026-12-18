#!/usr/bin/env bash
# Offline release tests: no git remote, credentials, Docker daemon or registry.
set -euo pipefail
script=$PWD/.github/release.sh
work=$(mktemp -d)
trap '[[ -d $work && $work == /* && $work != / ]] && rm -rf -- "$work"' EXIT
cd "$work"
amd=sha256:$(printf 'a%.0s' {1..64})
arm=sha256:$(printf 'b%.0s' {1..64})
archives=micro-v1.2.3-linux
GITHUB_EVENT_PATH=$PWD/event.json
GITHUB_REPOSITORY=qubeekio/micro
GITHUB_ACTOR=test GH_TOKEN=fake GITHUB_RUN_ID=42 GITHUB_RUN_ATTEMPT=1
GITHUB_SHA=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
branch=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb

# Only the commands expected from the release script are accepted.
git() {
  case "$*" in
    'rev-parse HEAD') echo "$GITHUB_SHA" ;;
    "merge-base --is-ancestor $GITHUB_SHA $branch") [[ $scenario != unrelated ]] ;;
    *) return 1 ;;
  esac
}

gh() {
  case "$*" in
    "api $repo/branches/1.x")
      local protected=true
      if [[ $scenario == *unprotected ]]; then protected=false; fi
      printf '{"name":"1.x","protected":%s,"commit":{"sha":"%s"}}' "$protected" "$branch" ;;
    "api $repo/commits/refs%2Ftags%2F$GITHUB_REF_NAME")
      printf '{"sha":"%s"}' "$tag_sha" ;;
    "api $repo") printf '{"visibility":"%s"}' "$live_repo" ;;
    "api $package")
      case $scenario in
        inaccessible) return 1 ;;
        empty) return 0 ;;
        changed) if [[ -f pushed ]]; then echo '{"visibility":"public"}'; return; fi ;;
      esac
      printf '{"visibility":"%s"}' "$live_package" ;;
    "api --paginate --slurp $repo/releases?per_page=100")
      if [[ $scenario == draft ]]; then echo '[[{"tag_name":"v1.2.3","draft":true}]]'; else echo '[[]]'; fi ;;
    'release create v1.2.3 --verify-tag '*)
      [[ $* == *"--generate-notes $RUNNER_TEMP/native/SHA256SUMS $RUNNER_TEMP/native/$archives-amd64.tar.gz $RUNNER_TEMP/native/$archives-arm64.tar.gz" ]] || return 1
      grep -Fq "$registry@$digest" notes.md || return 1
      echo release >>writes ;;
    *) return 1 ;;
  esac
}

curl() {
  if [[ $1 == -fsS ]]; then echo '{"token":"fake"}'; return; fi
  [[ $2 == -o && ${!#} == https://ghcr.io/v2/qubeekio/micro/manifests/1.2.3 ]] || return 1
  if [[ -f pushed || $scenario == existing || $scenario == resume* || ($scenario == race && -f uploaded) ]]; then
    local second=$arm arch=arm64
    case $scenario in
      resume-duplicate) arch=amd64 ;;
      mismatch) second=sha256:$(printf 'c%.0s' {1..64}) ;;
    esac
    cat >"$3" <<INDEX
{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[
  {"mediaType":"application/vnd.oci.image.manifest.v1+json","platform":{"os":"linux","architecture":"amd64"},"digest":"$amd"},
  {"mediaType":"application/vnd.oci.image.manifest.v1+json","platform":{"os":"linux","architecture":"$arch"},"digest":"$second"}
]}
INDEX
    if [[ $scenario == retag && -f verified ]]; then echo >>"$3"; fi
    echo 200
  elif [[ $scenario == ambiguous ]]; then
    : >"$3"; echo 404
  elif [[ $scenario == denied ]]; then
    echo 403
  else
    echo '{"errors":[{"code":"MANIFEST_UNKNOWN"}]}' >"$3"; echo 404
  fi
}

skopeo() {
  case "$*" in
    "copy oci:$RUNNER_TEMP/oci-amd64 docker-daemon:micro:release-amd64"|"copy oci:$RUNNER_TEMP/oci-arm64 docker-daemon:micro:release-arm64") : ;;
    "copy --preserve-digests oci:$RUNNER_TEMP/oci-amd64 docker://$registry@$amd") echo amd64 >>writes ;;
    "copy --preserve-digests oci:$RUNNER_TEMP/oci-arm64 docker://$registry@$arm") echo arm64 >>writes; touch uploaded ;;
    *) return 1 ;;
  esac
}

docker() {
  case $1 in
    login) read -r -n4 password && [[ $password == fake ]] ;;
    logout) : ;;
    buildx)
      [[ $* == "buildx imagetools create --tag $registry:1.2.3 $registry@$amd $registry@$arm" ]] || return 1
      echo index >>writes; touch pushed ;;
    pull) [[ $* == "pull --platform linux/amd64 $registry@$amd" || $* == "pull --platform linux/arm64 $registry@$arm" ]] ;;
    inspect)
      local platform run=42
      case $2 in
        micro:release-amd64|"$registry@$amd") platform=amd64 ;;
        micro:release-arm64|"$registry@$arm") platform=arm64 ;;
        *) return 1 ;;
      esac
      if [[ $platform == arm64 && $scenario == resume-foreign ]]; then run=41; fi
      if [[ $platform == arm64 && $scenario == wrong-arch ]]; then platform=amd64; fi
      printf '[{"Os":"linux","Architecture":"%s","Config":{"Labels":{"org.opencontainers.image.revision":"%s","org.opencontainers.image.version":"v1.2.3","io.qubeek.release-run":"%s"}}}]' "$platform" "$GITHUB_SHA" "$run" ;;
    run)
      case ${!#} in
        --version) echo 'Micro v1.2.3' ;;
        validate)
          [[ $* != *arm64* || $scenario != invalid-config ]] || return 1
          if [[ $* == *"$registry@$arm"* ]]; then touch verified; fi ;;
        *) return 1 ;;
      esac ;;
    *) return 1 ;;
  esac
}

fixtures() (
  cd "$RUNNER_TEMP"
  mkdir native oci-amd64 oci-arm64 .github
  for arch in amd64 arm64; do
    hash=$amd
    if [[ $arch == arm64 ]]; then hash=$arm; fi
    printf '{"manifests":[{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"%s"}]}' "$hash" >"oci-$arch/index.json"
    echo "$arch" >"native/$archives-$arch.tar.gz"
  done
  (cd native && sha256sum micro-*.tar.gz >SHA256SUMS)
  case $scenario in
    no-sums) : >native/SHA256SUMS ;;
    missing) : >"native/$archives-arm64.tar.gz" ;;
    extra) touch native/unexpected ;;
    corrupt) echo oops >>"native/$archives-amd64.tar.gz" ;;
  esac
  cat >.github/scan-image.sh <<'SCAN'
set -eu
[[ -z ${GH_TOKEN+x} ]]
echo "scan $1" >>writes
[[ ! -f fail-scan || $1 == micro:release-amd64 || $1 == *@sha256:a* ]]
SCAN
  if [[ $scenario == *scan-failure ]]; then touch fail-scan; fi
)

check() {
  local scenario=$1 live_repo=$2 live_package=$3 MICRO_PUBLIC_RELEASES=$4 expected=${5:-}
  local GITHUB_EVENT_NAME=push GITHUB_REF_NAME=v1.2.3 tag_sha=$GITHUB_SHA private=true status
  local RUNNER_TEMP=$PWD/$scenario GITHUB_RUN_ATTEMPT=1
  case $scenario in
    resume*) GITHUB_RUN_ATTEMPT=2 ;;
    pr) GITHUB_EVENT_NAME=pull_request ;;
    major) GITHUB_REF_NAME=v2.0.0 ;;
    invalid) GITHUB_REF_NAME=v1.02.3 ;;
    moved) tag_sha=$branch ;;
  esac
  local GITHUB_REF=refs/tags/$GITHUB_REF_NAME IMAGE=ghcr.io/qubeekio/micro:${GITHUB_REF_NAME#v}
  if [[ $live_repo == public || $scenario == stale ]]; then private=false; fi
  printf '{"created":true,"deleted":false,"forced":false,"repository":{"private":%s}}' "$private" >event.json
  mkdir "$scenario"
  fixtures
  set +e
  (cd "$scenario" && source "$script") >log 2>&1
  status=$?
  set -e
  local writes=''
  if [[ -f $scenario/writes ]]; then writes=$(<"$scenario/writes"); fi
  if [[ $writes != "$expected" || ($status == 0 && $expected != *release) || ($status != 0 && $expected == *release) ]]; then
    printf 'Failed %s: exit=%s writes=%s\n' "$scenario" "$status" "$writes" >&2
    cat log >&2
    exit 1
  fi
  echo "ok: $scenario"
}

scans=$'scan micro:release-amd64\nscan micro:release-arm64'
uploads=$scans$'\namd64\narm64'
published=$uploads$'\nindex'
success=$published$'\nrelease'
check default private private '' "$success"
check explicit private private false "$success"
check opt-in public public true "$success"
check public-default public public ''
check uppercase public public TRUE
check mixed private public ''
check inverse public private true
check premature private private true
check internal private internal ''
check changed private private '' "$published"
check private-unprotected private private '' "$success"
check public-unprotected public public true
for test in pr major invalid moved unrelated stale draft inaccessible empty denied ambiguous existing; do
  check "$test" private private ''
done
for test in missing no-sums extra corrupt; do
  check "$test" private private ''
done
check wrong-arch private private '' 'scan micro:release-amd64'
check invalid-config private private '' 'scan micro:release-amd64'
check scan-failure private private '' "$scans"
check race private private '' "$uploads"
check mismatch private private '' "$published"
check retag private private '' "$published"
first="scan ghcr.io/qubeekio/micro@$amd"
both=$first$'\n'"scan ghcr.io/qubeekio/micro@$arm"
check resume private private '' "$both"$'\nrelease'
check resume-duplicate private private ''
check resume-foreign private private '' "$first"
check resume-scan-failure private private '' "$both"
