#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
set -euo pipefail
umask 077
cd -P -- "$(dirname -- "$0")"
export PATH=/usr/lib/postgresql/16/bin:/usr/bin:/bin
if (( EUID == 0 )) || [[ ! "$PWD" =~ ^/[a-zA-Z0-9_./-]+$ || ${#PWD} -gt 75 ]]; then
  echo 'Use a non-root account and a short absolute path (ASCII letters, digits, dot, underscore, hyphen).' >&2
  exit 1
fi
# Do not inherit credentials, alternate databases, providers or deployment paths.
if [[ ${1:-} != --clean ]]; then
  exec env -i HOME="$HOME" PATH="$PATH" LANG=C.UTF-8 bash ./start.sh --clean
fi
[[ -x ./drive && -s web/index.html ]]
nginx="$PWD/runtime/usr/sbin/nginx"
"$nginx" -p "$PWD/" -c nginx.conf -e stderr -t
ports=$(ss -H -ltn '( sport = :8080 or sport = :8088 )')
if [[ -n "$ports" ]]; then
  echo 'Ports 8080 and 8088 must be free.' >&2
  exit 1
fi

export DRIVE_STATE="$PWD/data/state" BULK_DIR="$PWD/data/bulk" DRIVE_BACKUP="$PWD/data/backup"
export DRIVE_PG_SOCKET="$PWD/data/socket" DRIVE_PG_PORT=5433 DRIVE_PG_DATABASE=postgres
export DRIVE_PORT=8080 DRIVE_ORIGIN=http://127.0.0.1:8088 DRIVE_TRUST_LOCAL_PROXY=1
pg="$PWD/data/postgres"
if [[ ! -e data && ! -L data ]]; then
  mkdir -m 700 data
  mkdir -m 700 data/{state,bulk,backup,socket}
  initdb -D "$pg" --auth-local=peer --auth-host=reject --encoding=UTF8 --locale=C
fi
for dir in data data/{state,bulk,backup,socket,postgres}; do
  [[ -d "$dir" && -O "$dir" && ! -L "$dir" && $(stat -c %a "$dir") == 700 ]] || exit 1
done
[[ $(cat "$pg/PG_VERSION") == 16 ]]
exec 9<data
flock -n 9 || exit 1

cleanup() {
  trap - EXIT INT TERM
  if [[ -n ${proxy:-} ]]; then kill -TERM "$proxy" 2>/dev/null || :; fi
  if [[ -n ${backend:-} ]]; then kill -TERM "$backend" 2>/dev/null || :; fi
  wait || :
  pg_ctl -D "$pg" -m fast -w stop
}
pg_ctl -D "$pg" -l "$PWD/data/postgres.log" -o "-h '' -k $DRIVE_PG_SOCKET -p $DRIVE_PG_PORT -c unix_socket_permissions=0700" -w start 9<&-
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
./drive 9<&- &
backend=$!
"$nginx" -p "$PWD/" -c nginx.conf -e stderr -g 'daemon off;' 9<&- &
proxy=$!
wait -n "$backend" "$proxy"
