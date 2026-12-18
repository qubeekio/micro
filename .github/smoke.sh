#!/usr/bin/env bash
# Run from a clean checkout. Use a fresh project, random loopback ports and disposable data.
set -euo pipefail
project="micro-check-$(openssl rand -hex 8)"
# Use the exact image that passed the vulnerability scan.
compose() {
  docker compose --env-file /dev/null -p "$project" -f compose.yaml -f - "$@" <<'YAML'
services:
  micro:
    image: micro:ci
YAML
}
export APP_DB_DRIVER=sqlite APP_DB_DSN=/data/micro.db APP_CLAM_ADDR=''
export APP_PUBLIC_ENABLED=true APP_MANAGE_ENABLED=true APP_MCP_ENABLED=true
export PUBLIC_BIND=127.0.0.1 MANAGE_BIND=127.0.0.1 MCP_BIND=127.0.0.1
export PUBLIC_PORT=0 MANAGE_PORT=0 MCP_PORT=0
APP_TOKEN=$(openssl rand -hex 32)
APP_EDITOR_TOKEN=$(openssl rand -hex 32)
export APP_TOKEN APP_EDITOR_TOKEN
trap 'compose down --volumes' EXIT
compose up --no-build --pull never -d --wait --wait-timeout 90
public=$(compose port micro 8080)
manage=$(compose port micro 8081)
[[ $public == 127.0.0.1:* && $manage == 127.0.0.1:* ]]
curl --noproxy '*' -fsS "http://$public/healthz" >/dev/null
curl --noproxy '*' -fsS "http://$public/api/v1/articles" | jq -e '.total == 0 and .items == []' >/dev/null
curl --noproxy '*' -fsS -H "Authorization: Bearer $APP_EDITOR_TOKEN" "http://$manage/manage" >/dev/null
compose exec -T micro micro healthcheck
# The runtime has no shell. Inspect files from the host.
container=$(compose ps -q micro)
doc=/usr/share/doc/micro
docker cp "$container:$doc/alpine-packages.json" - | tar -xO | jq -e '
  any(.[]; .name == "vips") and all(.[]; .origin != "busybox")' >/dev/null
for file in modules.txt go/LICENSE native/GPL-2 native/LGPL-2.1 native/musl-COPYRIGHT; do
  [[ $(docker cp "$container:$doc/third_party_licenses/$file" - | tar -xO | wc -c) -gt 0 ]]
done
echo 'Fresh Compose startup passed.'
