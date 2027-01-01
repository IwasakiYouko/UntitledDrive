#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
set -euo pipefail
[[ "$GITHUB_ACTIONS" == true && "$RUNNER_ENVIRONMENT" == github-hosted && $EUID != 0 ]]
cd "$(mktemp -d "$RUNNER_TEMP/ud.XXXXXXXX")"
cp "$RUNNER_TEMP/out/"* .
sha256sum -c ./*.sha256
tar -xzf "untitleddrive-$VERSION-linux-amd64.tar.gz"
apt-get download nginx nginx-common
for deb in nginx*.deb; do dpkg-deb -x "$deb" runtime; done

url=http://127.0.0.1:8088
check() {
  curl -fsS "$url/" | cmp - web/index.html
  curl -fsS "$url/healthz" | jq -e '.status == "ok"'
  curl -fsS "$url/readyz" | jq -e '.status == "ok" and .checks.database == "ok" and .checks.migrations == "ok" and .checks.defaultPool == "ok"'
}
# Keep the setup token and all server logs private, even on failure.
umask 077
for pass in first restart; do
  echo "Native startup: $pass"
  ./start.sh >"$pass.log" 2>&1 &
  pid=$!
  trap 'kill -TERM "$pid" 2>/dev/null || true' EXIT
  for i in {1..60}; do
    kill -0 "$pid"
    if curl -fs "$url/readyz" -o /dev/null; then break; fi
    sleep 1
  done
  check
  grep -q 'setup token ' "$pass.log"
  kill -TERM "$pid"
  wait "$pid" || test $? = 143
  trap - EXIT
done

mv compose.min.yml compose.yml
export COMPOSE_PROJECT_NAME="ud-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT"
docker compose config --quiet
grep -Fxq "  image: $IMAGE" compose.yml
docker compose config --images | grep -Fq "@${IMAGE#*@}"
docker compose pull
trap 'docker compose down -v' EXIT
docker compose up -d --wait --wait-timeout 180
check
docker compose down
docker compose up -d --wait --wait-timeout 180
check
