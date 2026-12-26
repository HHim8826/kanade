#!/usr/bin/env bash
# What uninstalling removes (review #326): the functions of kanade.sh, with the service, the program
# and the answers made up, on data directories in a temporary one. Music stays unless DELETE MUSIC
# is typed. Run: bash scripts/uninstall_test.sh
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
not() { ! "$@"; }

check_root() { :; }
require_installed() { :; }
detect_init() { :; }
service_stop() { :; }
remove_service() { :; }
remove_static() { :; }
id() { return 1; } # no account to remove
kanade() { printf 'local\tmanaged\t3\tMusic\t%s\n' "$DATA_DIR/library"; }
confirm() { return 0; }
ask() { # the answers of a case, one a call (called in a subshell: counted in a file)
  local n
  n=$(($(cat "$tmp/asked") + 1))
  echo "$n" >"$tmp/asked"
  printf '%s\n' "${answers[$((n - 1))]:-}"
}

# try NAME WHERE ANSWERS...: installs with a song in WHERE (relative to data, or an absolute path; ""
# none), uninstalls with the answers; its output in $out.
try() {
  local where=$2 d
  INSTALL_DIR="$tmp/$1"
  DATA_DIR="$INSTALL_DIR/data"
  BIN="$INSTALL_DIR/kanade"
  MANAGER_PATH="$tmp/$1-manager"
  STATE_FILE="$tmp/$1-etc/manager.conf"
  shift 2
  answers=("$@")
  mkdir -p "$DATA_DIR"/{staging/uploads,downloads/3,cache/heads,thumbs,lite,aria2,imports,logs,backups,models} "$(dirname "$STATE_FILE")"
  touch "$BIN" "$STATE_FILE" "$DATA_DIR"/{db.sqlite,db.sqlite-wal,config.json,kanade.lock} "$DATA_DIR/cache/x.1"
  song=""
  if [ -n "$where" ]; then
    case "$where" in /*) d="$where" ;; *) d="$DATA_DIR/$where" ;; esac
    mkdir -p "$d/library/Band"
    touch "$d/.kanade-store"
    song="$d/library/Band/01 Song.flac"
    echo song >"$song"
  fi
  echo 0 >"$tmp/asked"
  out=$(do_uninstall)
}
own_gone() { [ ! -e "$DATA_DIR/db.sqlite" ] && [ ! -e "$DATA_DIR/backups" ] && [ ! -e "$DATA_DIR/cache" ] && [ ! -e "$DATA_DIR/imports" ]; }
says() { [[ "$out" == *"$1"* ]]; }

try proposed library DELETE
ok "data/library: DELETE keeps the song" test -f "$song"
ok "data/library: Kanade's own data is gone" own_gone
ok "data/library: it is listed, with its files" says "$DATA_DIR/library（1 個檔案"
ok "data/library: it says where the music is" says "Music（$DATA_DIR/library）：3 首"

try deeper "my/own/folder" DELETE
ok "a folder further down: DELETE keeps the song" test -f "$song"
ok "a folder further down: Kanade's own data is gone" own_gone
ok "a folder further down: listed by its path" says "$DATA_DIR/my/own/folder（1 個檔案"

try outside "$tmp/nas" DELETE "DELETE MUSIC"
ok "outside the data directory: the song stays" test -f "$song"
ok "outside the data directory: nothing else is asked" test "$(cat "$tmp/asked")" = 1
ok "outside the data directory: the install directory is gone" not test -e "$INSTALL_DIR"

try none "" DELETE
ok "no folder: the install directory is gone" not test -e "$INSTALL_DIR"
ok "no folder: nothing else is asked" test "$(cat "$tmp/asked")" = 1

try kept library ""
ok "not deleted: the database stays" test -f "$DATA_DIR/db.sqlite"
ok "not deleted: the song stays" test -f "$song"
ok "not deleted: the program is gone" not test -e "$BIN"

try again library DELETE DELETE
ok "DELETE twice keeps the song" test -f "$song"

try all library DELETE "DELETE MUSIC"
ok "DELETE MUSIC removes it all" not test -e "$INSTALL_DIR"

try odd "downloads/old" DELETE # where a storage location cannot be put today
ok "a storage location in a folder of Kanade's stays" test -f "$song"

try inbox "" ""
mkdir -p "$DATA_DIR/imports/Album" "$DATA_DIR/no mark"
touch "$BIN" "$DATA_DIR/imports/Album/01.flac" "$DATA_DIR/no mark/02.flac"
echo 0 >"$tmp/asked"
answers=(DELETE)
out=$(do_uninstall)
ok "files put in imports stay" test -f "$DATA_DIR/imports/Album/01.flac"
ok "a folder without a mark stays" test -f "$DATA_DIR/no mark/02.flac"
ok "a folder without a mark is listed" says "$DATA_DIR/no mark（1 個檔案"

# Every folder the server makes is one uninstalling knows.
while IFS= read -r name; do
  [ "$name" = imports ] || ok "data/$name is removed by name" test -n "$(printf '%s\n' "${OWN_DATA[@]}" | grep -x "$name")"
done < <(sed -n 's/^\tDir[A-Za-z0-9]* *= "\([a-z0-9]*\)".*/\1/p' "$here/../server/internal/config/config.go")

[ "$fails" = 0 ] || {
  echo "$fails failed"
  exit 1
}
