#!/usr/bin/env bash
set -euo pipefail

curl -fsSL --retry 3 -o "$RUNNER_TEMP/trivy.tgz" \
  https://github.com/aquasecurity/trivy/releases/download/v0.77.0/trivy_0.77.0_Linux-64bit.tar.gz
echo "c9504e6ff8184b91e8e7266c84ad8538f76347f1e5488e07cb083855883cd9a6  $RUNNER_TEMP/trivy.tgz" | sha256sum -c -
tar xzf "$RUNNER_TEMP/trivy.tgz" -C "$RUNNER_TEMP" trivy
"$RUNNER_TEMP/trivy" image --image-src docker --scanners vuln --severity HIGH,CRITICAL \
  --ignore-unfixed --exit-code 1 "$1"
