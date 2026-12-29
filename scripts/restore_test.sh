#!/usr/bin/env bash
# What restoring a backup does when the database is healthy, damaged, gone or full of a newer
# version's changes: the functions of kanade.sh, with the service, the program and the answers made
# up, on data directories in a temporary one. Run: bash scripts/restore_test.sh
# shellcheck disable=SC1090,SC2034
set -u
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
source <(sed '$d' "$here/kanade.sh") # all but its last line, which runs it

fails=0
ok() { # ok WHAT CONDITION...
  local what=$1
  shift
  if "$@"; then echo "ok   $what"; else echo "FAIL $what" && fails=$((fails + 1)); fi
}

check_root() { :; }
require_installed() { :; }
detect_init() { :; }
stop_service() { echo stop >>"$tmp/service"; }
service_start() { echo start >>"$tmp/service"; }
wait_up() { return 0; }
confirm() { return 0; }
ask() { echo "$2"; } # what is proposed
install() { command install -m 600 "${@: -2:1}" "${@: -1}"; } # nobody to give the files to
kanade() { # backup FILE: the program can read a database that says so
  [ "$1" = backup ] && grep -q "readable" "$DATA_DIR/db.sqlite" 2>/dev/null && cp "$DATA_DIR/db.sqlite" "$2"
}
RUN_USER=$(id -un)

# try NAME DATABASE: restores with DATABASE in place ("": none), its output in $out.
try() {
  DATA_DIR="$tmp/$1/data"
  mkdir -p "$DATA_DIR/backups"
  printf 'SQLite format 3\0good' >"$DATA_DIR/backups/kanade-1.sqlite"
  touch -d '1 hour ago' "$DATA_DIR/backups/kanade-1.sqlite"
  printf 'SQLite format 3\0upgraded' >"$DATA_DIR/backups/failed-v9-2.sqlite" # the newest
  [ -z "$2" ] || printf '%s' "$2" >"$DATA_DIR/db.sqlite"
  [ -z "$2" ] || printf 'log of %s' "$2" >"$DATA_DIR/db.sqlite-wal"
  : >"$tmp/service"
  out=$( (do_restore) 2>&1)
}
restored() { cmp -s "$DATA_DIR/backups/kanade-1.sqlite" "$DATA_DIR/db.sqlite" && [ ! -e "$DATA_DIR/db.sqlite-wal" ]; }
kept() { [ "$(cat "$DATA_DIR"/backups/$1 2>/dev/null)" = "$2" ]; }
restarted() { [ "$(tr '\n' ' ' <"$tmp/service")" = "stop start " ]; }

try healthy "readable"
ok "a healthy database is replaced by the backup, not by what a failed update left" restored
ok "and kept as a backup" kept 'before-restore-*.sqlite' readable
ok "with the service stopped meanwhile" restarted

try damaged "garbage"
ok "a damaged one is replaced too" restored
ok "its files kept as they were" kept 'unread-*.sqlite' garbage
ok "with its log" kept 'unread-*.sqlite-wal' "log of garbage"
ok "with the service stopped meanwhile" restarted

try gone ""
ok "one that is gone is put back" restored
ok "with the service started" restarted

put_back_db() { return 1; } # no room
try full "garbage"
ok "without room for it nothing changes" kept '../db.sqlite' garbage
ok "and the service runs again" restarted

[ "$fails" = 0 ] || { echo "$fails failed" && exit 1; }
