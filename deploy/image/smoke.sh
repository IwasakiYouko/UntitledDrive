#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Only run in an ephemeral GitHub-hosted runner. Never read a deployment .env.
set -euo pipefail
[[ "$GITHUB_ACTIONS" == true && "$RUNNER_ENVIRONMENT" == github-hosted ]]
root=$(mktemp -d "$RUNNER_TEMP/drive-smoke.XXXXXXXX")
export SSD_PGDATA="$root/pgdata" SSD_STATE="$root/state" SSD_PG_PASSWORD_FILE="$root/password"
export HDD_BULK="$root/bulk" HDD_BACKUP="$root/backup" HDD_PROXY_TMP="$root/proxy"
export DRIVE_PROXY_PORT=18088
sudo install -d -o 999 -g 999 -m 0700 "$SSD_PGDATA" "$SSD_STATE" "$HDD_BULK" "$HDD_BACKUP" "$HDD_PROXY_TMP"
(umask 077; openssl rand -hex 24 > "$SSD_PG_PASSWORD_FILE")
sudo chown 999:999 "$SSD_PG_PASSWORD_FILE"
compose=(docker compose --env-file /dev/null -p "smoke-${GITHUB_RUN_ID}-${GITHUB_RUN_ATTEMPT}" -f deploy/image/compose.yml)
"${compose[@]}" config --quiet
"${compose[@]}" config --images | grep -Fx "$IMAGE"
"${compose[@]}" pull postgres
trap '"${compose[@]}" down -v' EXIT
"${compose[@]}" up -d --pull never --wait --wait-timeout 180
base="http://127.0.0.1:$DRIVE_PROXY_PORT"
curl -fsS "$base/" | cmp - "$RUNNER_TEMP/context/dist/index.html"
curl -fsS "$base/healthz" | jq -e '.status == "ok"'
curl -fsS "$base/readyz" | jq -e '.status == "ok" and .checks.database == "ok" and .checks.migrations == "ok" and .checks.defaultPool == "ok"'
"${compose[@]}" exec -T drive curl -fsS -o /dev/null http://127.0.0.1:8080/healthz
# No node credentials or network. Verify the executable reaches its mandatory input check.
if docker run --rm --network none --entrypoint /opt/drive/drive-node "$IMAGE" > "$root/node" 2>&1; then
  exit 1
fi
grep -q 'NODE_ROOT required' "$root/node"
docker cp "$("${compose[@]}" ps -q drive):/usr/share/untitleddrive/." - | gzip -1 > "$RUNNER_TEMP/release/runtime-sources.tar.gz"
