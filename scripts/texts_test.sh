#!/usr/bin/env bash
# The languages of kanade.sh: every text has all of them, with the same values to fill in, and the
# right one is spoken. Run: bash scripts/texts_test.sh
# shellcheck disable=SC1090,SC2034
set -u
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
source <(sed '$d' "$here/kanade.sh") # all but its last line, which runs it

fails=0
is() { # is WHAT GOT WANT
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: $2, not $3" && fails=$((fails + 1)); fi
}
values() { grep -o '{[1-9]}' <<<"$1" | sort -u | tr -d '\n'; }

grep -o "(m '[^']*'" "$here/kanade.sh" | sed "s/^(m '//; s/'\$//" | sort -u >"$tmp/used"
# Texts of the script that are not said through m: an 'echo "中文"' somebody added.
bare=$(sed -n '1,/^# ---- the other languages/p' "$here/kanade.sh" | grep -v '^ *#' | sed "s/(m '[^']*'//g" |
  LC_ALL=C.UTF-8 grep -P '[\x{3400}-\x{9fff}]' | grep -vE '1\) 繁體中文|2\) 简体中文|4\) 日本語|是 \| はい|16\) 語言|語言只能是')
is "every text is said through m" "$bare" ""
for code in zh-Hans en ja; do
  speak "$code"
  missing=0 wrong=0
  while IFS= read -r t; do
    if [ -z "${T[$t]+x}" ]; then
      echo "     $code lacks: $t"
      missing=$((missing + 1))
    elif [ "$(values "$t")" != "$(values "${T[$t]}")" ]; then
      echo "     $code: other values in: ${T[$t]}"
      wrong=$((wrong + 1))
    fi
  done <"$tmp/used"
  is "$code: texts missing" "$missing" 0
  is "$code: texts with other values" "$wrong" 0
  is "$code: as many texts as are used" "${#T[@]}" "$(wc -l <"$tmp/used" | tr -d ' ')"
done

T=(['a {1}']='{2}, {1}')
is "values are put in as they are" "$(m 'a {1}' '{2} & \1' 'b')" 'b, {2} & \1'
is "a text nobody translated" "$(m 'c {1} {2}' x)" 'c x '

spoken() { # spoken ASKED KEPT INSTALLED LC_ALL LANG
  (
    STATE_FILE="$tmp/etc/manager.conf"
    rm -rf "${tmp:?}/etc"
    mkdir "$tmp/etc"
    [ -z "$2" ] || save_lang "$2"
    [ -z "$3" ] || touch "$STATE_FILE"
    LC_ALL=$4 LC_MESSAGES="" LANG=$5
    choose_lang "$1" 2>/dev/null
    echo "$KLANG"
  ) 2>/dev/null
}
is "the system's: Japanese" "$(spoken "" "" "" "" ja_JP.UTF-8)" ja
is "the system's: Simplified Chinese" "$(spoken "" "" "" "" zh_CN.UTF-8)" zh-Hans
is "the system's: Traditional Chinese" "$(spoken "" "" "" "" zh_HK)" zh-Hant
is "the system's: British English" "$(spoken "" "" "" "" en_GB.UTF-8)" en
is "the system's: LC_ALL first" "$(spoken "" "" "" en_US.UTF-8 ja_JP.UTF-8)" en
is "the system's: none" "$(spoken "" "" "" "" C.UTF-8)" zh-Hant
is "installed before there were others" "$(spoken "" "" yes "" en_US.UTF-8)" zh-Hant
is "the one chosen before" "$(spoken "" en yes "" ja_JP.UTF-8)" en
is "the one asked for" "$(spoken zh-CN en yes "" ja_JP.UTF-8)" zh-Hans
is "one there is not" "$(spoken xx "" "" "" "")" ""

export KANADE_DIR="$tmp/none" LANG=C.UTF-8
unset LC_ALL LC_MESSAGES KANADE_LANG
is "--lang before the command" "$(bash "$here/kanade.sh" --lang en help | head -n 1)" "Kanade management script"
is "--lang after the command" "$(bash "$here/kanade.sh" help --lang=ja | head -n 1)" "Kanade 管理スクリプト"
is "KANADE_LANG" "$(KANADE_LANG=zh-Hans bash "$here/kanade.sh" help | head -n 1)" "Kanade 管理脚本"
bash "$here/kanade.sh" --lang xx help >/dev/null 2>&1
is "--lang of one there is not" "$?" 1

# Kept where anyone can read it, as "please run this as root" is said to others.
STATE_FILE="$tmp/kept/manager.conf" BIN="$tmp/kept/kanade"
check_root() { :; }
(umask 077 && do_language ja >/dev/null)
is "nothing is kept before it is installed" "$(ls "$tmp/kept" 2>/dev/null)" ""
mkdir "$tmp/kept" && touch "$BIN" && chmod 755 "$BIN"
(umask 077 && do_language ja >/dev/null)
is "language ja" "$(cat "$tmp/kept/language") $(stat -c '%a' "$tmp/kept" "$tmp/kept/language" | tr '\n' ' ')" "ja 755 644 "

# An installation keeps the language there would be without --lang, which is for the one command
# (review #337); the one of KANADE_LANG, or chosen in the menu, it keeps. main and do_install are the
# script's; the download, the program, the account and the service are made up.
installs() { # installs KANADE_LANG ARGS...: the first line of help afterwards
  (
    STATE_FILE="$tmp/new-etc/manager.conf"
    rm -rf "${tmp:?}/new" "${tmp:?}/new-etc"
    export KANADE_DIR="$tmp/new" KANADE_YES=1 KANADE_PUBLIC_URL=https://music.example.com KANADE_LISTEN=127.0.0.1:1 KANADE_INIT=none
    export LANG=ja_JP.UTF-8 KANADE_LANG=$1
    shift
    for f in check_linux detect_arch need_tools fetch install_deps kanade install_manager write_service service_start wait_up chown id; do
      eval "$f() { :; }"
    done
    ask_trusted_proxy() { :; }
    autostart_enabled() { return 1; }
    installed_version() { echo v0; }
    download_release() { echo program >"$1/kanade"; }
    (main "$@") >"$tmp/out" 2>&1 </dev/null || echo "not installed: $(tail -n 1 "$tmp/out")"
    [ -x "$KANADE_DIR/kanade" ] || echo "no program"
    KANADE_LANG=""
    main help | head -n 1
  )
}
is "the system's stays after an installation" "$(installs "" install)" "Kanade 管理スクリプト"
is "--lang en install" "$(installs "" --lang en install)" "Kanade 管理スクリプト"
grep -q 'Install Kanade' "$tmp/out"
is "--lang en install speaks English" "$?" 0
is "KANADE_LANG=en, installed" "$(installs en install)" "Kanade management script"
is "KANADE_LANG=en --lang zh-Hans install" "$(installs en --lang zh-Hans install)" "Kanade management script"
(
  LANG=ja_JP.UTF-8 STATE_FILE="$tmp/none/manager.conf" BIN="$tmp/none/kanade"
  choose_lang "" en
  do_language zh-Hans >/dev/null
  echo "$KEEP_LANG"
) >"$tmp/out"
is "chosen in the menu, kept" "$(cat "$tmp/out")" zh-Hans

[ "$fails" = 0 ] || {
  echo "$fails failed"
  exit 1
}
