#!/usr/bin/env bash
###############################################################################
#
# Kanade 安裝與管理腳本
#
#   curl -fsSL https://github.com/HHim8826/kanade/releases/latest/download/kanade.sh -o kanade.sh && sudo bash kanade.sh
#
# 腳本和程式來自同一個 release；release 的 SHA256SUMS 也有這個腳本的校驗值。
#
# 不帶參數時顯示選單；也可以直接下指令：
#   install | update | uninstall | status | start | stop | restart | log |
#   autostart | password | backup | restore | config | tools | language | version | help
#
# Speaks English, 日本語, 简体中文 and 繁體中文: the system's language, or --lang en (ja, zh-Hans,
# zh-Hant) with any command; "kanade-manager language en" to keep it.
#
# 需要：Linux（amd64 或 arm64）、root、curl、tar、sha256sum。服務管理用 systemd、OpenRC 或
# SysV（/etc/init.d 與 rc 連結）；都沒有時（例如容器）在背景執行，有 cron 時可用 @reboot 開機
# 啟動。安裝時會設好開機自動啟動，之後可用 kanade-manager autostart 開關。update 會一併把
# kanade-manager 換成同一版的腳本。安裝後可用 kanade-manager 開啟這個選單。
#
# aria2 和 FFmpeg 先用系統的套件管理員安裝；套件庫沒有時（RHEL 系、Amazon Linux 等）改用
# GitHub 上的靜態版，放在安裝位置的 tools/。之後補裝：kanade-manager tools。
#
# 不經詢問安裝（自動化）時可設定：
#   KANADE_YES=1                 全部採用預設或下列設定
#   KANADE_LANG=en               語言：zh-Hant、zh-Hans、en、ja（沒有時看系統的語系）
#   KANADE_PUBLIC_URL=https://…  公開網址
#   KANADE_LISTEN=127.0.0.1:8080 監聽位址
#   KANADE_TRUSTED_PROXY=…       前面的代理：cloudflare、loopback（本機的 Nginx、Caddy）或代理的位址
#   KANADE_ADMIN=admin           管理員帳號
#   KANADE_GH_PROXY=https://…/   GitHub 下載代理（結尾要有 /）
#   KANADE_VERSION=v1.2.3        指定版本（預設最新）
#   KANADE_DIR=/opt/kanade       安裝位置（資料在其中的 data/）
#   KANADE_DEPS=skip             不安裝 aria2 和 FFmpeg
#   KANADE_INIT=systemd|openrc|sysv|none  指定服務管理方式
#   KANADE_RELEASE_URL=…         從其他位置下載（目錄內直接放 VERSION、SHA256SUMS 和壓縮檔）
#
###############################################################################

set -o pipefail

# The language this script speaks: Traditional Chinese, as its texts are written, or the one of the
# texts_… below that speak loads into T. What m is not told of is said in Traditional Chinese.
KLANG="zh-Hant"
KEEP_LANG="zh-Hant" # the one an installation keeps
declare -A T=()

# m TEXT VALUE...: TEXT in the language, with {1}, {2}… filled in.
m() {
  local rest="${T[$1]:-$1}" out="" n
  shift
  while [[ "$rest" =~ \{([1-9])\} ]]; do
    n=${BASH_REMATCH[1]}
    out+="${rest%%"{$n}"*}${!n:-}"
    rest=${rest#*"{$n}"}
  done
  printf '%s' "$out$rest"
}

# lang_of NAME: the language a name stands for, a locale's (zh_CN.UTF-8) or a code; nothing for others.
lang_of() {
  case "$(printf '%s' "${1%%[.@]*}" | tr '[:upper:]_' '[:lower:]-')" in
  zh-hans* | zh-cn* | zh-sg* | zh-my*) echo zh-Hans ;;
  zh | zh-*) echo zh-Hant ;;
  en | en-*) echo en ;;
  ja | ja-*) echo ja ;;
  esac
}

speak() { # speak CODE
  KLANG=$1
  T=()
  case "$1" in
  zh-Hans) texts_zh_Hans ;;
  en) texts_en ;;
  ja) texts_ja ;;
  esac
}

# lang_file: where the language chosen is kept. Not in the state file, which only root can read:
# "help" and "please run this as root" are said to others.
lang_file() { printf '%s/language' "$(dirname "$STATE_FILE")"; }

save_lang() { # save_lang CODE
  local f
  f=$(lang_file)
  mkdir -p "$(dirname "$f")" && printf '%s\n' "$1" >"$f" && chmod 755 "$(dirname "$f")" && chmod 644 "$f"
}

# choose_lang ASKED [ONCE]: the language asked for (KANADE_LANG), the one chosen before, or, before
# Kanade is installed, the system's. An installation from before there were others stays as it was.
# ONCE (--lang) is spoken instead for this command alone: an installation keeps the one there would
# be without it (KEEP_LANG, review #337).
choose_lang() {
  local code kept="" asked="${2:-$1}"
  [ -z "$asked" ] || [ -n "$(lang_of "$asked")" ] ||
    die "語言只能是 zh-Hant、zh-Hans、en 或 ja。 The language must be zh-Hant, zh-Hans, en or ja."
  [ -r "$(lang_file)" ] && read -r kept <"$(lang_file)"
  if [ -n "$1" ]; then
    code=$(lang_of "$1")
  elif [ -n "$kept" ]; then
    code=$(lang_of "$kept")
  elif [ -e "$STATE_FILE" ]; then
    code=zh-Hant
  else
    code=$(lang_of "${LC_ALL:-${LC_MESSAGES:-${LANG:-}}}")
  fi
  KEEP_LANG="${code:-zh-Hant}"
  speak "$([ -n "${2:-}" ] && lang_of "$2" || echo "$KEEP_LANG")"
}

REPO="HHim8826/kanade"
MANAGER_PATH="/usr/local/bin/kanade-manager"
STATE_FILE="/etc/kanade/manager.conf"
SERVICE="kanade"
RUN_USER="kanade"
SYSTEMD_DIR="/etc/systemd/system"
INIT_D="/etc/init.d"
RC_ROOT="/etc" # rc0.d … rc6.d

# Static aria2 and FFmpeg for systems whose packages have neither: the builds Kanade is developed
# and tested with, each pinned by its checksum, so every install gets the same one (review #262).
# aria2 publishes no Linux build. FFmpeg's is BtbN's build of the release branch from the last day
# of a month: those are kept about two years, the daily ones about two weeks. To move to a newer one,
# change the tag, the build's name and both checksums together (its checksums.sha256 lists them).
ARIA2_STATIC="https://github.com/abcfy2/aria2-static-build/releases/download/1.37.0"
ARIA2_SHA256_amd64="e0a09b12ef67f35f8a8e4fdddbec851d235b7c31da549d0578bff459032b499a"
ARIA2_SHA256_arm64="0c681a89a40e0f82d1f5137608e86257eb0af201459c002941ea098f2b8c26b6"
FFMPEG_STATIC="https://github.com/BtbN/FFmpeg-Builds/releases/download/autobuild-2026-09-30-13-08"
FFMPEG_BUILD="ffmpeg-n8.1.3-9-g29e619e767"
FFMPEG_BRANCH="8.1"
FFMPEG_SHA256_amd64="97ce978979194b5cf7e06a5e68020dbdaa7a4f3294c5452b6a1bc347100dbb79"
FFMPEG_SHA256_arm64="10523d1e0be6b3ce62a9708cc50815c4b5eb5f36ae147fbe2afeecda6f2d6845"

RED='\033[1;31m'
GREEN='\033[1;32m'
YELLOW='\033[1;33m'
CYAN='\033[1;36m'
RESET='\033[0m'

info() { printf "${GREEN}%s${RESET}\n" "$*"; }
warn() { printf "${YELLOW}%s${RESET}\n" "$*"; }
error() { printf "${RED}%s${RESET}\n" "$*" >&2; }
die() {
  error "$*"
  exit 1
}
tint() { printf "$1%s${RESET}" "$2"; } # tint COLOR TEXT
line() { printf '%s\n' "────────────────────────────────────────────────────────────"; }

# Temporary directories of this run, removed when it ends: done, failed or interrupted. The list
# is global, as a local variable is gone by the time the shell exits (review #71); the traps are
# set again in each new one, as a menu command runs in a subshell, which starts without them.
TEMPS=()
cleanup() { [ ${#TEMPS[@]} -eq 0 ] || rm -rf "${TEMPS[@]}"; }
new_temp() { # new_temp VAR: a new temporary directory in VAR
  local d
  d=$(mktemp -d) || die "$(m '無法建立暫存目錄。')"
  TEMPS+=("$d")
  trap cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM HUP
  printf -v "$1" '%s' "$d"
}

# ask PROMPT DEFAULT: reads an answer from the terminal (also when the script came through a pipe);
# with KANADE_YES or no terminal, the default.
ask() {
  local prompt="$1" def="${2:-}" answer=""
  if [ -n "${KANADE_YES:-}" ] || ! { true </dev/tty; } 2>/dev/null; then
    printf '%s\n' "$def"
    return
  fi
  if [ -n "$def" ]; then
    read -r -p "$prompt [$def]: " answer </dev/tty
  else
    read -r -p "$prompt: " answer </dev/tty
  fi
  printf '%s\n' "${answer:-$def}"
}

# confirm PROMPT [y|n]: yes or no, with a default.
confirm() {
  local def="${2:-y}" answer
  answer=$(ask "$1 (y/n)" "$def")
  case "$answer" in
  [Yy] | [Yy][Ee][Ss] | 是 | はい) return 0 ;;
  *) return 1 ;;
  esac
}

# ---- the machine ----

check_linux() {
  [ "$(uname -s)" = "Linux" ] || die "$(m '這個腳本只支援 Linux。')"
}

check_root() {
  [ "$(id -u)" -eq 0 ] || die "$(m '請用 root 執行（例如：sudo kanade-manager {1}）。' "$*")"
}

detect_arch() {
  case "$(uname -m)" in
  x86_64 | amd64) ARCH="amd64" ;;
  aarch64 | arm64) ARCH="arm64" ;;
  *) die "$(m '目前只提供 amd64 和 arm64 的版本，這台機器是 {1}。可以從原始碼編譯：https://github.com/{2}' "$(uname -m)" "$REPO")" ;;
  esac
}

detect_init() {
  if [ -n "${KANADE_INIT:-}" ]; then
    INIT_TYPE="$KANADE_INIT"
  elif command -v systemctl >/dev/null 2>&1 && [ "$(cat /proc/1/comm 2>/dev/null)" = "systemd" ]; then
    INIT_TYPE="systemd"
  elif command -v rc-service >/dev/null 2>&1 && command -v openrc-run >/dev/null 2>&1; then
    INIT_TYPE="openrc"
  elif sysv_available; then
    INIT_TYPE="sysv"
  else
    INIT_TYPE="none"
  fi
  case "$INIT_TYPE" in
  systemd | openrc | sysv | none) ;;
  *) die "$(m 'KANADE_INIT 只能是 systemd、openrc、sysv 或 none。')" ;;
  esac
}

# sysv_available: the machine boots with SysV init, which runs the /etc/init.d scripts linked from
# /etc/rc2.d … rc5.d (sysvinit; also virtual machines whose own init runs those links). A
# container's first process is not init, so it does not count.
sysv_available() {
  [ "$(cat /proc/1/comm 2>/dev/null)" = "init" ] && [ -d "$INIT_D" ] && [ -d "$RC_ROOT/rc2.d" ]
}

need_tools() {
  local missing=""
  for t in curl tar sha256sum; do
    command -v "$t" >/dev/null 2>&1 || missing="$missing $t"
  done
  [ -z "$missing" ] || die "$(m '缺少：{1}。請先安裝後再執行。' "$missing")"
}

# install_packages PKG...: with the system's package manager; false when there is none or it fails.
install_packages() {
  if command -v apt-get >/dev/null 2>&1; then
    if [ -z "${APT_UPDATED:-}" ]; then
      DEBIAN_FRONTEND=noninteractive apt-get update -qq || return 1
      APT_UPDATED=1
    fi
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq "$@"
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y "$@"
  elif command -v yum >/dev/null 2>&1; then
    yum install -y "$@"
  elif command -v apk >/dev/null 2>&1; then
    apk add --no-cache "$@"
  elif command -v pacman >/dev/null 2>&1; then
    pacman -Sy --noconfirm "$@"
  elif command -v zypper >/dev/null 2>&1; then
    zypper --non-interactive install "$@"
  else
    return 1
  fi
}

# Where Kanade finds them (among other places): the static builds in tools/ of the install
# directory, or PATH. Empty when there is none.
aria2_path() {
  if [ -x "$INSTALL_DIR/tools/aria2/aria2c" ]; then
    printf '%s\n' "$INSTALL_DIR/tools/aria2/aria2c"
  else
    command -v aria2c 2>/dev/null
  fi
}

ffmpeg_path() {
  local d="$INSTALL_DIR/tools/ffmpeg/bin"
  if [ -x "$d/ffmpeg" ] && [ -x "$d/ffprobe" ]; then
    printf '%s\n' "$d/ffmpeg"
  elif command -v ffmpeg >/dev/null 2>&1 && command -v ffprobe >/dev/null 2>&1; then
    command -v ffmpeg
  fi
}

missing_tools() {
  [ -n "$(aria2_path)" ] || printf ' aria2'
  [ -n "$(ffmpeg_path)" ] || printf ' ffmpeg'
}

# unzip_one ZIP NAME OUT: one file out of a zip archive, with whatever this system has for it.
unzip_one() {
  if command -v unzip >/dev/null 2>&1; then
    unzip -p "$1" "$2" >"$3"
  elif command -v bsdtar >/dev/null 2>&1; then
    bsdtar -xOf "$1" "$2" >"$3"
  elif command -v python3 >/dev/null 2>&1; then
    python3 -c 'import sys, zipfile; sys.stdout.buffer.write(zipfile.ZipFile(sys.argv[1]).read(sys.argv[2]))' "$1" "$2" >"$3"
  else
    return 1
  fi
}

# untar_xz ARCHIVE DIR MEMBER...: those members of a .tar.xz into DIR.
untar_xz() {
  local archive="$1" dir="$2"
  shift 2
  if command -v xz >/dev/null 2>&1; then
    tar -xJf "$archive" -C "$dir" "$@"
  elif command -v python3 >/dev/null 2>&1; then
    python3 - "$archive" "$dir" "$@" <<'EOF'
import sys, tarfile
want = set(sys.argv[3:])
safe = {"filter": "data"} if hasattr(tarfile, "data_filter") else {}
with tarfile.open(sys.argv[1]) as t:
    for m in t:  # in one pass: the archive is compressed, going back means decompressing again
        if m.name in want:
            t.extract(m, sys.argv[2], **safe)
            want.discard(m.name)
            if not want:
                break
sys.exit(1 if want else 0)
EOF
  else
    return 1
  fi
}

# static_aria2 WORK: aria2c into tools/aria2.
static_aria2() {
  local work="$1" arch sum zip
  case "$ARCH" in
  amd64) arch="x86_64" sum="$ARIA2_SHA256_amd64" ;;
  arm64) arch="aarch64" sum="$ARIA2_SHA256_arm64" ;;
  esac
  zip="aria2-$arch-linux-musl_static.zip"
  info "$(m '下載 aria2 靜態版（約 6 MB）……')"
  if ! fetch "$GH_PROXY$ARIA2_STATIC/$zip" "$work/$zip"; then
    warn "$(m '下載 aria2 失敗。')"
    return 1
  fi
  if ! printf '%s  %s\n' "$sum" "$work/$zip" | sha256sum -c --status; then
    warn "$(m 'aria2 校驗失敗（SHA-256 不符），沒有安裝。請重試，或換一個代理。')"
    return 1
  fi
  if ! unzip_one "$work/$zip" aria2c "$work/aria2c"; then
    warn "$(m '無法解開 aria2 的 zip 檔：需要 unzip、bsdtar 或 python3 其中之一。')"
    return 1
  fi
  chmod 755 "$work/aria2c"
  if ! "$work/aria2c" --version >/dev/null 2>&1; then
    warn "$(m '下載的 aria2 無法在這台機器執行。')"
    return 1
  fi
  install -d -m 755 "$INSTALL_DIR/tools/aria2"
  install -m 755 "$work/aria2c" "$INSTALL_DIR/tools/aria2/aria2c"
  info "$(m '已安裝 aria2：{1}/tools/aria2/aria2c' "$INSTALL_DIR")"
}

# static_ffmpeg WORK: ffmpeg and ffprobe into tools/ffmpeg/bin.
static_ffmpeg() {
  local work="$1" arch sum dir pkg free
  case "$ARCH" in
  amd64) arch="linux64" sum="$FFMPEG_SHA256_amd64" ;;
  arm64) arch="linuxarm64" sum="$FFMPEG_SHA256_arm64" ;;
  esac
  dir="$FFMPEG_BUILD-$arch-gpl-$FFMPEG_BRANCH"
  pkg="$dir.tar.xz"
  free=$(df -Pk "$INSTALL_DIR" 2>/dev/null | awk 'NR == 2 {print $4}')
  if [ "${free:-0}" -lt $((600 * 1024)) ]; then
    warn "$(m '{1} 所在的磁碟剩不到 600 MB，沒有下載 FFmpeg。' "$INSTALL_DIR")"
    return 1
  fi
  info "$(m '下載 FFmpeg {1} 靜態版（約 150 MB）……' "${FFMPEG_BUILD#ffmpeg-n}")"
  if ! fetch "$GH_PROXY$FFMPEG_STATIC/$pkg" "$work/$pkg"; then
    warn "$(m '下載 FFmpeg 失敗。')"
    return 1
  fi
  if ! printf '%s  %s\n' "$sum" "$work/$pkg" | sha256sum -c --status; then
    warn "$(m 'FFmpeg 校驗失敗（SHA-256 不符），沒有安裝。請重試，或換一個代理。')"
    return 1
  fi
  info "$(m '解壓縮 FFmpeg……')"
  if ! untar_xz "$work/$pkg" "$work" "$dir/bin/ffmpeg" "$dir/bin/ffprobe" "$dir/LICENSE.txt"; then
    warn "$(m '無法解壓縮 FFmpeg：需要 xz 或 python3。')"
    return 1
  fi
  rm -f "$work/$pkg"
  if ! "$work/$dir/bin/ffmpeg" -hide_banner -version >/dev/null 2>&1; then
    warn "$(m '下載的 FFmpeg 無法在這台機器執行（需要 glibc 2.28 以上）。')"
    return 1
  fi
  install -d -m 755 "$INSTALL_DIR/tools/ffmpeg" "$INSTALL_DIR/tools/ffmpeg/bin"
  # Moved, not copied: each is about 165 MB.
  chown 0:0 "$work/$dir/bin/ffmpeg" "$work/$dir/bin/ffprobe" "$work/$dir/LICENSE.txt"
  chmod 755 "$work/$dir/bin/ffmpeg" "$work/$dir/bin/ffprobe"
  chmod 644 "$work/$dir/LICENSE.txt"
  mv -f "$work/$dir/bin/ffmpeg" "$work/$dir/bin/ffprobe" "$INSTALL_DIR/tools/ffmpeg/bin/"
  mv -f "$work/$dir/LICENSE.txt" "$INSTALL_DIR/tools/ffmpeg/"
  info "$(m '已安裝 FFmpeg：{1}/tools/ffmpeg/bin/ffmpeg' "$INSTALL_DIR")"
}

# install_static NAME...: static builds of aria2 and FFmpeg. They are downloaded in the install
# directory, not /tmp, which can be in memory.
install_static() {
  local work="$INSTALL_DIR/tools/.download" t
  install -d -m 755 "$INSTALL_DIR/tools"
  rm -rf "$work"
  mkdir -p "$work"
  for t in "$@"; do
    case "$t" in
    aria2) static_aria2 "$work" ;;
    ffmpeg) static_ffmpeg "$work" ;;
    esac
  done
  rm -rf "$work"
  return 0
}

remove_static() {
  local d="$INSTALL_DIR/tools"
  rm -rf "$d/.download"
  rm -f "$d/aria2/aria2c" "$d/ffmpeg/bin/ffmpeg" "$d/ffmpeg/bin/ffprobe" "$d/ffmpeg/LICENSE.txt"
  rmdir "$d/aria2" "$d/ffmpeg/bin" "$d/ffmpeg" "$d" 2>/dev/null
  return 0
}

# aria2 downloads BitTorrent; FFmpeg converts lossless formats to FLAC and cuts CUE disc images.
# Kanade works without either, without those features. From the system's packages first; static
# builds for what those do not have.
install_deps() {
  [ "${KANADE_DEPS:-}" = "skip" ] && return 0
  local want p
  want=$(missing_tools)
  [ -n "$want" ] || return 0
  echo
  info "$(m 'Kanade 用 aria2 下載 BitTorrent，用 FFmpeg 轉檔與切割 CUE 整軌；沒有也能執行，只是少了這些功能。')"
  if confirm "$(m '要用系統的套件管理員安裝{1} 嗎？' "$want")" y; then
    for p in $want; do
      install_packages "$p" || warn "$(m '套件管理員裝不了 {1}。' "$p")"
    done
    want=$(missing_tools)
  fi
  if [ -n "$want" ]; then
    echo
    info "$(m '可以改用 GitHub 上的靜態版（Kanade 開發時用的同一版），裝在 {1}/tools，解除安裝時一併移除。' "$INSTALL_DIR")"
    case "$want" in
    *ffmpeg*) echo "  $(m 'FFmpeg 要下載約 150 MB，裝好後佔約 330 MB。')" ;;
    esac
    if confirm "$(m '要下載{1} 的靜態版嗎？' "$want")" y; then
      [ -n "${PROXY_ASKED:-}" ] || ask_proxy
      # shellcheck disable=SC2086
      install_static $want
    fi
  fi
  [ -n "$(aria2_path)" ] || warn "$(m '沒有 aria2c：BitTorrent 下載會停用。之後可以用 kanade-manager tools 安裝。')"
  [ -n "$(ffmpeg_path)" ] || warn "$(m '沒有 FFmpeg：APE、WAV、整軌 CUE 等檔案會等到裝了 FFmpeg 再處理。之後可以用 kanade-manager tools 安裝。')"
  return 0
}

# ---- state ----

load_state() {
  INSTALL_DIR="${KANADE_DIR:-/opt/kanade}"
  GH_PROXY="${KANADE_GH_PROXY:-}"
  if [ -r "$STATE_FILE" ]; then # only root can read it; help and version run without
    # shellcheck disable=SC1090
    . "$STATE_FILE"
    [ -n "${KANADE_DIR:-}" ] && INSTALL_DIR="$KANADE_DIR"
    [ -n "${KANADE_GH_PROXY:-}" ] && GH_PROXY="$KANADE_GH_PROXY"
  fi
  DATA_DIR="$INSTALL_DIR/data"
  BIN="$INSTALL_DIR/kanade"
  [ -n "${SAVED_INIT:-}" ] && [ -z "${KANADE_INIT:-}" ] && KANADE_INIT="$SAVED_INIT"
}

save_state() {
  mkdir -p "$(dirname "$STATE_FILE")"
  {
    printf 'INSTALL_DIR=%q\n' "$INSTALL_DIR"
    printf 'SAVED_INIT=%q\n' "$INIT_TYPE"
    printf 'GH_PROXY=%q\n' "$GH_PROXY"
  } >"$STATE_FILE"
  chmod 600 "$STATE_FILE"
}

installed() { [ -x "$BIN" ]; }

require_installed() {
  installed || die "$(m '還沒有安裝 Kanade（找不到 {1}）。' "$BIN")"
}

# sh_quote WORD: WORD as one word for any POSIX shell (dash, BusyBox), whatever it has in it.
sh_quote() { printf "'%s'" "${1//\'/\'\\\'\'}"; }

# path_ok PATH: whether the services' files can name PATH (review #257): systemd's units and the
# init scripts give a quote, a backslash, $, % and ` meanings of their own. Spaces, brackets and
# letters of any language are fine.
path_ok() {
  case "$1" in
  *[\'\"\\\$%\`]* | *[[:cntrl:]]*) return 1 ;;
  esac
}

# as_service CMD...: runs a command as the service user.
as_service() {
  if command -v runuser >/dev/null 2>&1; then
    runuser -u "$RUN_USER" -- "$@"
  else
    local cmd="" a
    for a in "$@"; do cmd+="$(sh_quote "$a") "; done
    su -s /bin/sh "$RUN_USER" -c "$cmd"
  fi
}

kanade() { as_service "$BIN" -data "$DATA_DIR" "$@"; }

installed_version() {
  installed && "$BIN" version 2>/dev/null | awk '{print $2}'
}

# setting KEY: from the data directory's config.json.
setting() {
  kanade config 2>/dev/null | sed -n "s/^ *\"$1\": \"\(.*\)\",\{0,1\}$/\1/p"
}

# ask_trusted_proxy: which proxy in front tells a client's address, for the login throttle (the
# trusted_proxy setting); prints it.
ask_trusted_proxy() {
  if [ -n "${KANADE_YES:-}" ]; then
    printf '%s' "${KANADE_TRUSTED_PROXY:-}"
    return 0
  fi
  {
    echo
    info "$(m '前面是哪一種代理？')"
    echo "  $(m 'Kanade 用它分辨登入來自哪裡：選錯時，別人可以假冒來源不斷猜密碼；不選時，所有人算同一個來源，')"
    echo "  $(m '一個人猜錯幾次密碼就會讓所有人 15 分鐘內無法用密碼登入。')"
    echo "  $(m '1) Cloudflare：Cloudflare Tunnel，或經 Cloudflare 代理（橘色雲朵）到這台的 Nginx、Caddy')"
    echo "  $(m '2) 這台機器上的 Nginx、Caddy 等（前面沒有 Cloudflare）')"
    echo "  $(m '3) 其他或不確定（之後可用 kanade-manager config 設定）')"
  } >&2
  case "$(ask "$(m '請選擇')" "3")" in
  1) printf 'cloudflare' ;;
  2) printf 'loopback' ;;
  *) printf '' ;;
  esac
}

local_url() {
  local listen host port
  listen=$(setting listen)
  port="${listen##*:}"
  host="${listen%:*}"
  case "$host" in
  "" | 0.0.0.0 | "[::]" | ::) host="127.0.0.1" ;;
  esac
  printf 'http://%s:%s' "$host" "$port"
}

# ---- downloads ----

release_url() { # release_url FILE
  if [ -n "${KANADE_RELEASE_URL:-}" ]; then
    printf '%s/%s' "${KANADE_RELEASE_URL%/}" "$1"
  elif [ -n "${WANT_VERSION:-}" ] && [ "$WANT_VERSION" != "latest" ]; then
    printf '%shttps://github.com/%s/releases/download/%s/%s' "$GH_PROXY" "$REPO" "$WANT_VERSION" "$1"
  else
    printf '%shttps://github.com/%s/releases/latest/download/%s' "$GH_PROXY" "$REPO" "$1"
  fi
}

fetch() { # fetch URL FILE
  local i
  for i in 1 2 3; do
    if curl -fL --connect-timeout 15 --retry 2 -o "$2" "$1" && [ -s "$2" ]; then
      return 0
    fi
    [ "$i" -lt 3 ] && warn "$(m '下載失敗，{1} 秒後重試……' "$((i * 3))")" && sleep $((i * 3))
  done
  return 1
}

ask_proxy() {
  PROXY_ASKED=1
  [ -n "${KANADE_RELEASE_URL:-}" ] && return
  echo
  info "$(m '在中國大陸連 GitHub 較慢時，可以用代理（https 開頭、/ 結尾，例如 https://ghproxy.net/）。')"
  GH_PROXY=$(ask "$(m 'GitHub 代理（不用就直接按 Enter）')" "$GH_PROXY")
  if [ -n "$GH_PROXY" ]; then
    case "$GH_PROXY" in
    https://*/) ;;
    https://*) GH_PROXY="$GH_PROXY/" ;;
    *) die "$(m '代理位址要以 https:// 開頭。')" ;;
    esac
  fi
}

latest_version() {
  local tmp
  new_temp tmp
  if fetch "$(release_url VERSION)" "$tmp/VERSION" 2>/dev/null; then
    tr -d ' \r\n' <"$tmp/VERSION"
  fi
}

# download_release DIR: the program for this machine into DIR/kanade, checked against SHA256SUMS.
download_release() {
  local dir="$1" pkg="kanade-linux-$ARCH.tar.gz"
  info "$(m '下載 {1} ……' "$pkg")"
  fetch "$(release_url "$pkg")" "$dir/$pkg" || die "$(m '下載失敗：{1}' "$(release_url "$pkg")")"
  fetch "$(release_url SHA256SUMS)" "$dir/SHA256SUMS" || die "$(m '下載校驗檔失敗。')"
  (cd "$dir" && grep " $pkg\$" SHA256SUMS | sha256sum -c --status) || die "$(m '檔案校驗失敗（SHA-256 不符），已停止。請重試，或換一個代理。')"
  tar -xzf "$dir/$pkg" -C "$dir" || die "$(m '解壓縮失敗。')"
  [ -x "$dir/kanade" ] || die "$(m '壓縮檔裡沒有 kanade。')"
  "$dir/kanade" version >/dev/null 2>&1 || die "$(m '下載的程式無法在這台機器執行。')"
}

# install_manager [FILE]: this script as kanade-manager (the release's copy when given one). Every
# way in checks what it installs (review #131): the release's copy as script_ok does, this script as
# a whole one. One that fails leaves kanade-manager as it was, says so and returns 1.
install_manager() {
  local src="${1:-}"
  if [ -n "$src" ] && [ -s "$src" ]; then
    if ! script_ok "$(dirname "$src")"; then
      warn "$(m '下載的管理腳本沒有通過檢查，kanade-manager 沒有更新。')"
      return 1
    fi
  else
    src="${BASH_SOURCE[0]}"
  fi
  if [ -f "$src" ] && [ "$(readlink -f "$src")" != "$(readlink -f "$MANAGER_PATH" 2>/dev/null)" ]; then
    if ! script_whole "$src"; then
      warn "$(m '這個腳本不完整，kanade-manager 沒有更新。')"
      return 1
    fi
    install -m 755 "$src" "$MANAGER_PATH"
  elif [ ! -x "$MANAGER_PATH" ]; then
    warn "$(m '沒有安裝 kanade-manager：請把這個腳本存成檔案再執行（curl … -o kanade.sh && sudo bash kanade.sh）。')"
  fi
}

# ---- the service ----

write_service() {
  case "$INIT_TYPE" in
  systemd)
    cat >"$SYSTEMD_DIR/$SERVICE.service" <<EOF
[Unit]
Description=Kanade music server
Documentation=https://github.com/$REPO
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=$RUN_USER
Group=$RUN_USER
WorkingDirectory=$INSTALL_DIR
ExecStart="$BIN" -data "$DATA_DIR" serve
Restart=on-failure
RestartSec=5
# Kanade stops its aria2 itself, after aria2 has saved what it was doing.
KillMode=mixed
TimeoutStopSec=60
LimitNOFILE=65535
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=full
ReadWritePaths="$DATA_DIR"

[Install]
WantedBy=multi-user.target
EOF
    systemctl daemon-reload
    systemctl enable "$SERVICE" >/dev/null 2>&1
    ;;
  openrc)
    cat >"$INIT_D/$SERVICE" <<EOF
#!/sbin/openrc-run
# Written by kanade-manager (https://github.com/$REPO).
name="kanade"
description="Kanade music server"
pidfile="/run/$SERVICE.pid"
kanade_bin=$(sh_quote "$BIN")
kanade_data=$(sh_quote "$DATA_DIR")
kanade_dir=$(sh_quote "$INSTALL_DIR")
kanade_user=$(sh_quote "$RUN_USER")

depend() {
	need net
	use dns logger
}

# Started and stopped here rather than by command and command_args: OpenRC reads those with eval
# to start and splits them to stop, so a folder with a space in its name could not be both (review
# #257). The log's folder is made first: start-stop-daemon opens the log, it does not make its
# folder (review #256).
start() {
	checkpath --directory --owner "\$kanade_user:\$kanade_user" "\$kanade_data/logs" || return 1
	ebegin "Starting \$name"
	start-stop-daemon --start --exec "\$kanade_bin" --user "\$kanade_user:\$kanade_user" --chdir "\$kanade_dir" \\
		--stdout "\$kanade_data/logs/stdout.log" --stderr "\$kanade_data/logs/stdout.log" \\
		--background --make-pidfile --pidfile "\$pidfile" -- -data "\$kanade_data" serve
	eend \$?
}

stop() {
	ebegin "Stopping \$name"
	start-stop-daemon --stop --exec "\$kanade_bin" --pidfile "\$pidfile" --retry TERM/60/KILL/5
	eend \$?
}
EOF
    chmod 755 "$INIT_D/$SERVICE"
    rc-update add "$SERVICE" default >/dev/null 2>&1
    ;;
  sysv)
    write_sysv_script
    autostart_on
    ;;
  none)
    if command -v crontab >/dev/null 2>&1 && confirm "$(m '這台機器沒有 systemd、OpenRC 或 SysV。要加一個 @reboot 排程，開機時自動啟動嗎？')" y; then
      autostart_on
    fi
    ;;
  esac
}

# write_sysv_script: /etc/init.d/kanade for SysV init. It starts the service as its account in the
# background and keeps its process ID in /run; a process that exited but was never reaped (a
# zombie) counts as stopped.
write_sysv_script() {
  local q_bin q_data q_dir q_user q_log
  q_bin=$(sh_quote "$BIN")
  q_data=$(sh_quote "$DATA_DIR")
  q_dir=$(sh_quote "$INSTALL_DIR")
  q_user=$(sh_quote "$RUN_USER")
  q_log=$(sh_quote "$DATA_DIR/logs/stdout.log")
  cat >"$INIT_D/$SERVICE" <<EOF
#!/bin/sh
### BEGIN INIT INFO
# Provides:          $SERVICE
# Required-Start:    \$remote_fs \$network
# Required-Stop:     \$remote_fs \$network
# Default-Start:     2 3 4 5
# Default-Stop:      0 1 6
# Short-Description: Kanade music server
### END INIT INFO
# Written by kanade-manager (https://github.com/$REPO).

BIN=$q_bin
DATA=$q_data
DIR=$q_dir
RUN_USER=$q_user
LOG=$q_log
PIDFILE=\${KANADE_PIDFILE:-/run/$SERVICE.pid}

# alive: the pidfile names this Kanade, running: a process with its command line, not a zombie. A
# pid taken since by another program counts as stopped, and nothing is sent to it (review #130).
alive() {
	[ -r "\$PIDFILE" ] || return 1
	pid=\$(cat "\$PIDFILE" 2>/dev/null)
	case "\$pid" in '' | *[!0-9]*) return 1 ;; esac
	[ -r "/proc/\$pid/stat" ] || return 1
	state=\$(sed 's/^.*) //' "/proc/\$pid/stat" 2>/dev/null | cut -d' ' -f1)
	[ -n "\$state" ] && [ "\$state" != Z ] && [ "\$state" != X ] || return 1
	[ "\$(tr '\\0' '\\n' 2>/dev/null <"/proc/\$pid/cmdline")" = "\$(printf '%s\\n' "\$BIN" -data "\$DATA" serve)" ]
}

start() {
	if alive; then
		echo "kanade is already running"
		return 0
	fi
	mkdir -p "\$DATA/logs" && chown "\$RUN_USER:\$RUN_USER" "\$DATA/logs" 2>/dev/null
	cd "\$DIR" || return 1
	cmd='exec nohup "\$0" -data "\$1" serve >>"\$2" 2>&1 </dev/null & echo \$!'
	if [ "\$(id -un)" = "\$RUN_USER" ]; then
		sh -c "\$cmd" "\$BIN" "\$DATA" "\$LOG" >"\$PIDFILE"
	elif command -v runuser >/dev/null 2>&1; then
		runuser -u "\$RUN_USER" -- sh -c "\$cmd" "\$BIN" "\$DATA" "\$LOG" >"\$PIDFILE"
	else
		su -s /bin/sh "\$RUN_USER" -c "sh -c '\$cmd' '\$BIN' '\$DATA' '\$LOG'" >"\$PIDFILE"
	fi
	sleep 1
	alive
}

stop() {
	if alive; then
		pid=\$(cat "\$PIDFILE")
		kill -TERM "\$pid" 2>/dev/null
		i=0
		while alive && [ \$i -lt 60 ]; do
			sleep 1
			i=\$((i + 1))
		done
		if alive; then
			kill -KILL "\$pid" 2>/dev/null
			sleep 1
		fi
	fi
	rm -f "\${PIDFILE:?}"
}

case "\$1" in
start) start ;;
stop) stop ;;
restart | force-reload) stop && start ;;
status)
	if alive; then
		echo "kanade is running (pid \$(cat "\$PIDFILE"))"
	else
		echo "kanade is not running"
		exit 3
	fi
	;;
*)
	echo "Usage: \$0 {start|stop|restart|status}" >&2
	exit 2
	;;
esac
EOF
  chmod 755 "$INIT_D/$SERVICE"
}

# ---- starting at boot ----

autostart_enabled() {
  case "$INIT_TYPE" in
  systemd) systemctl is-enabled --quiet "$SERVICE" 2>/dev/null ;;
  openrc) rc-update show default 2>/dev/null | grep -qw "$SERVICE" ;;
  sysv) compgen -G "$RC_ROOT/rc[2-5].d/S[0-9][0-9]$SERVICE" >/dev/null ;;
  none) command -v crontab >/dev/null 2>&1 && crontab -l 2>/dev/null | grep -q "kanade-manager start" ;;
  esac
}

autostart_on() {
  case "$INIT_TYPE" in
  systemd) systemctl enable "$SERVICE" >/dev/null 2>&1 ;;
  openrc) rc-update add "$SERVICE" default >/dev/null 2>&1 ;;
  sysv)
    if command -v update-rc.d >/dev/null 2>&1 && [ "$RC_ROOT" = /etc ]; then
      update-rc.d "$SERVICE" defaults >/dev/null 2>&1 && return 0
    fi
    # The init script's rc links: S in the levels that run it, K in the others. (Written in plain
    # loops: some machines have no /dev/fd for process substitution.)
    local l
    for l in 2 3 4 5; do
      if [ -d "$RC_ROOT/rc$l.d" ]; then ln -sf "../init.d/$SERVICE" "$RC_ROOT/rc$l.d/S50$SERVICE"; fi
    done
    for l in 0 1 6; do
      if [ -d "$RC_ROOT/rc$l.d" ]; then ln -sf "../init.d/$SERVICE" "$RC_ROOT/rc$l.d/K01$SERVICE"; fi
    done
    autostart_enabled
    ;;
  none)
    command -v crontab >/dev/null 2>&1 || return 1
    (crontab -l 2>/dev/null | grep -v "kanade-manager start"; echo "@reboot $MANAGER_PATH start >/dev/null 2>&1") | crontab -
    ;;
  esac
}

autostart_off() {
  case "$INIT_TYPE" in
  systemd) systemctl disable "$SERVICE" >/dev/null 2>&1 ;;
  openrc) rc-update del "$SERVICE" default >/dev/null 2>&1 ;;
  sysv)
    if command -v update-rc.d >/dev/null 2>&1 && [ "$RC_ROOT" = /etc ]; then
      update-rc.d -f "$SERVICE" remove >/dev/null 2>&1
    fi
    local link
    for link in "${RC_ROOT:?}"/rc[0-6].d/[SK][0-9][0-9]"${SERVICE:?}"; do
      if [ -L "$link" ]; then rm -f "$link"; fi
    done
    ;;
  none)
    if command -v crontab >/dev/null 2>&1; then
      crontab -l 2>/dev/null | grep -v "kanade-manager start" | crontab -
    fi
    ;;
  esac
  return 0
}

# service_written: the service's own file is in place (a unit, an init script).
service_written() {
  case "$INIT_TYPE" in
  systemd) [ -f "$SYSTEMD_DIR/$SERVICE.service" ] ;;
  openrc | sysv) [ -x "$INIT_D/$SERVICE" ] ;;
  none) return 0 ;;
  esac
}

autostart_name() {
  case "$INIT_TYPE" in
  systemd) echo "systemd" ;;
  openrc) echo "OpenRC" ;;
  sysv) echo "$(m 'SysV（{1}/{2}）' "$INIT_D" "$SERVICE")" ;;
  none) echo "cron @reboot" ;;
  esac
}

remove_service() {
  autostart_off
  case "$INIT_TYPE" in
  systemd)
    rm -f "${SYSTEMD_DIR:?}/${SERVICE:?}.service"
    systemctl daemon-reload
    ;;
  openrc | sysv) rm -f "${INIT_D:?}/${SERVICE:?}" ;;
  esac
}

# pattern: the service's command line, as a regular expression for pgrep (a folder may have brackets
# in its name, review #257).
pattern() { printf '^%s -data %s serve' "$(regex_quote "$BIN")" "$(regex_quote "$DATA_DIR")"; }
regex_quote() { printf '%s' "$1" | sed 's/[][\.*^$+?(){}|]/\\&/g'; }

# serving: the program answering is the file at $BIN now (review #91): every running Kanade process
# runs that very file, not one replaced since, which the process still holds (its /proc exe).
serving() {
  local pid ino none=1
  ino=$(stat -L -c %i "$BIN" 2>/dev/null) || return 1
  for pid in $(pgrep -f "$(pattern)"); do
    [ "$(stat -L -c %i "/proc/$pid/exe" 2>/dev/null)" = "$ino" ] || return 1
    none=0
  done
  return $none
}

running() {
  case "$INIT_TYPE" in
  systemd) systemctl is-active --quiet "$SERVICE" ;;
  openrc) rc-service "$SERVICE" status >/dev/null 2>&1 ;;
  sysv) "$INIT_D/$SERVICE" status >/dev/null 2>&1 ;;
  none) pgrep -f "$(pattern)" >/dev/null 2>&1 ;;
  esac
}

service_start() {
  # Where OpenRC, SysV and the start below send the program's output (review #256).
  mkdir -p "$DATA_DIR/logs" && chown "$RUN_USER:$RUN_USER" "$DATA_DIR/logs"
  case "$INIT_TYPE" in
  systemd) systemctl start "$SERVICE" ;;
  openrc) rc-service "$SERVICE" start >/dev/null ;;
  sysv) "$INIT_D/$SERVICE" start >/dev/null ;;
  none)
    running && return 0
    # Detached, holding none of this script's files open (a pipe it prints to, a terminal).
    (
      cd "$INSTALL_DIR" || exit 1
      if command -v runuser >/dev/null 2>&1; then
        exec nohup runuser -u "$RUN_USER" -- "$BIN" -data "$DATA_DIR" serve
      fi
      exec nohup su -s /bin/sh "$RUN_USER" -c "exec $(sh_quote "$BIN") -data $(sh_quote "$DATA_DIR") serve"
    ) >>"$DATA_DIR/logs/stdout.log" 2>&1 </dev/null &
    ;;
  esac
}

service_stop() {
  case "$INIT_TYPE" in
  systemd) systemctl stop "$SERVICE" ;;
  openrc) rc-service "$SERVICE" stop >/dev/null ;;
  sysv) "$INIT_D/$SERVICE" stop >/dev/null ;;
  none)
    pkill -TERM -f "$(pattern)" 2>/dev/null || return 0
    local i
    for i in $(seq 1 60); do
      running || return 0
      sleep 1
    done
    warn "$(m '60 秒內沒有停止，強制結束。')"
    pkill -KILL -f "$(pattern)" 2>/dev/null
    ;;
  esac
}

# stop_service: service_stop, then makes sure it is no longer running.
stop_service() {
  local i
  service_stop || return 1
  for i in 1 2 3 4 5; do
    running || return 0
    sleep 1
  done
  return 1
}

# wait_up: until the service answers, for up to 30 seconds; or 5 minutes while it is the same process
# still starting: a new version may have a large library's database to upgrade, on a slow disk.
wait_up() {
  local url began=$SECONDS pid="" now said=""
  url="$(local_url)/api/v1/passkeys/available"
  while [ $((SECONDS - began)) -lt 300 ]; do
    if [ "$(curl -s -o /dev/null -w '%{http_code}' --max-time 2 "$url")" = "200" ]; then
      return 0
    fi
    now=$(pgrep -o -f "$(pattern)" 2>/dev/null)
    if [ $((SECONDS - began)) -ge 30 ]; then
      [ -n "$now" ] && [ "$now" = "$pid" ] || return 1
      [ -n "$said" ] || echo "$(m '還在啟動（可能正在升級資料庫），繼續等…')"
      said=1
    fi
    pid=$now
    sleep 1
  done
  return 1
}

# ---- commands ----

do_install() {
  check_root
  if installed; then
    warn "$(m 'Kanade 已安裝在 {1}（{2}）。要更新請選「更新」。' "$INSTALL_DIR" "$(installed_version)")"
    return 1
  fi
  detect_arch
  detect_init
  need_tools
  line
  info "$(m '安裝 Kanade')"
  echo "  $(m '程式與資料：{1}（資料在 {2}）' "$INSTALL_DIR" "$DATA_DIR")"
  echo "  $(m '服務管理：{1}；以系統帳號 {2} 執行' "$INIT_TYPE" "$RUN_USER")"
  line
  INSTALL_DIR=$(ask "$(m '安裝位置')" "$INSTALL_DIR")
  case "$INSTALL_DIR" in
  /*) ;;
  *) die "$(m '安裝位置要用絕對路徑。')" ;;
  esac
  path_ok "$INSTALL_DIR" || die "$(m '安裝位置不能有引號、反斜線、$、%、` 或控制字元（空白、括號和中文都可以）。')"
  DATA_DIR="$INSTALL_DIR/data"
  BIN="$INSTALL_DIR/kanade"

  # How it is reached decides the address it listens on and the address it calls itself.
  local listen public port mode trusted="${KANADE_TRUSTED_PROXY:-}"
  echo
  info "$(m 'Kanade 怎麼被連到？')"
  echo "  $(m '1) 透過網域：Cloudflare Tunnel、Nginx、Caddy 等反向代理（建議）')"
  echo "     $(m '只在本機監聽，由代理提供 https。passkey 需要 https 網域。')"
  echo "  $(m '2) 直接用 IP 和連接埠')"
  echo "     $(m '連 Google Drive 時要多一步（授權後把瀏覽器的網址貼回）；密碼以未加密的 http 傳送，也不能用 passkey。')"
  mode=$(ask "$(m '請選擇')" "1")
  port=$(ask "$(m '連接埠')" "8080")
  case "$port" in
  '' | *[!0-9]*) die "$(m '連接埠要是數字。')" ;;
  esac
  if [ "$mode" = "2" ]; then
    local ip
    ip=$(curl -s4 --max-time 5 https://api.ipify.org 2>/dev/null || hostname -I 2>/dev/null | awk '{print $1}')
    listen="${KANADE_LISTEN:-0.0.0.0:$port}"
    public="${KANADE_PUBLIC_URL:-http://${ip:-127.0.0.1}:$port}"
  else
    listen="${KANADE_LISTEN:-127.0.0.1:$port}"
    public="${KANADE_PUBLIC_URL:-}"
    while [ -z "$public" ]; do
      public=$(ask "$(m '公開網址（例如 https://music.example.com）')" "")
      [ -n "${KANADE_YES:-}" ] && [ -z "$public" ] && die "$(m '請用 KANADE_PUBLIC_URL 指定公開網址。')"
    done
    trusted=$(ask_trusted_proxy)
  fi
  if (exec 3<>"/dev/tcp/127.0.0.1/${listen##*:}") 2>/dev/null; then
    die "$(m '連接埠 {1} 已被其他程式使用，請換一個。' "${listen##*:}")"
  fi
  local admin
  admin=$(ask "$(m '管理員帳號')" "${KANADE_ADMIN:-admin}")

  ask_proxy
  WANT_VERSION="${KANADE_VERSION:-latest}"

  local tmp
  new_temp tmp
  download_release "$tmp"
  fetch "$(release_url kanade.sh)" "$tmp/kanade.sh" >/dev/null 2>&1 || true
  if [ -s "$tmp/kanade.sh" ] && ! script_ok "$tmp"; then
    warn "$(m '下載的管理腳本沒有通過檢查，kanade-manager 不更新。')"
    rm -f "${tmp:?}/kanade.sh"
  fi

  # The program belongs to root; only the data directory to the service user.
  if ! id "$RUN_USER" >/dev/null 2>&1; then
    if command -v useradd >/dev/null 2>&1; then
      useradd --system --home-dir "$INSTALL_DIR" --no-create-home --shell /usr/sbin/nologin "$RUN_USER" 2>/dev/null ||
        useradd --system --home-dir "$INSTALL_DIR" --no-create-home --shell /sbin/nologin "$RUN_USER"
    else
      addgroup -S "$RUN_USER" 2>/dev/null
      adduser -S -D -H -h "$INSTALL_DIR" -s /sbin/nologin -G "$RUN_USER" "$RUN_USER"
    fi || die "$(m '無法建立系統帳號 {1}。' "$RUN_USER")"
  fi
  { mkdir -p "$INSTALL_DIR" "$DATA_DIR" && chmod 755 "$INSTALL_DIR"; } || die "$(m '無法建立 {1}。' "$INSTALL_DIR")"
  install -m 755 "$tmp/kanade" "$BIN" || die "$(m '無法寫入 {1}（磁碟空間不足？）。' "$BIN")"
  { chown "$RUN_USER:$RUN_USER" "$DATA_DIR" && chmod 700 "$DATA_DIR"; } || die "$(m '無法設定 {1} 的權限。' "$DATA_DIR")"
  install_deps

  kanade config set listen "$listen" >/dev/null || die "$(m '設定監聽位址失敗。')"
  kanade config set public_url "$public" >/dev/null || die "$(m '設定公開網址失敗。')"
  kanade config set trusted_proxy "$trusted" >/dev/null || die "$(m '設定代理失敗。')"
  # Installed again where the data was kept: its accounts stay.
  local password=""
  if [ -s "$DATA_DIR/db.sqlite" ]; then
    info "$(m '找到原有的資料（{1}），沿用其中的曲庫與帳號。' "$DATA_DIR")"
  else
    password=$(head -c 64 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 16)
    printf '%s\n' "$password" | kanade user add "$admin" >/dev/null 2>"$tmp/err" || die "$(m '建立管理員失敗：{1}' "$(cat "$tmp/err")")"
  fi

  { save_state && save_lang "$KEEP_LANG"; } || die "$(m '無法寫入 {1}。' "$STATE_FILE")"
  install_manager "$tmp/kanade.sh"
  write_service || die "$(m '無法建立服務。')"
  info "$(m '啟動服務……')"
  local ok=1
  { service_start && wait_up; } || ok=0

  echo
  line
  if [ "$ok" = 1 ]; then
    info "$(m 'Kanade {1} 安裝完成，已在執行。' "$(installed_version)")"
  else
    warn "$(m 'Kanade 已安裝，但 30 秒內沒有回應；請用 kanade-manager log 查看記錄。')"
  fi
  echo "  $(m '網址：{1}/app/' "$public")"
  [ "$mode" = "2" ] || echo "  $(m '本機：{1}/app/（請把網域的反向代理指到這裡）' "$(local_url)")"
  if [ -n "$password" ]; then
    echo "  $(m '帳號：{1}' "$admin")"
    echo "  $(m '密碼：{1}' "$password")"
  else
    echo "  $(m '帳號：沿用原有的帳號（忘了密碼可以用 kanade-manager password 重設）')"
  fi
  echo "  $(m '資料：{1}' "$DATA_DIR")"
  if autostart_enabled; then
    echo "  $(m '開機自動啟動：已開啟（{1}）' "$(autostart_name)")"
  else
    echo "  $(m '開機自動啟動：沒有設定（可用 kanade-manager autostart 開啟）')"
  fi
  line
  echo "$(m '下一步：')"
  echo "  $(m '1. 用上面的帳號登入，到「設定 → 音樂存放」選擇音樂要放在哪裡：Google Drive、OneDrive、R2／S3，')"
  echo "     $(m '或這台伺服器上的資料夾。')"
  if [ "$mode" = "2" ]; then
    echo "     $(m '用 IP 連線 Google Drive 時，授權後瀏覽器會停在打不開的 localhost 頁面，把那個網址貼回 Kanade 就完成了。')"
    echo "  $(m '2. 設好 https 網域（kanade-manager config 修改公開網址）後，可以在「設定 → 帳號」改用 passkey。')"
  else
    echo "  $(m '2. 登入後可以在「設定 → 帳號」改用 passkey。')"
  fi
  [ -n "$password" ] && echo "  $(m '這組密碼只顯示這一次；忘了可以用 kanade-manager password 重設。')"
  echo "  $(m '之後輸入 kanade-manager 開啟管理選單。')"
  [ "$mode" = "2" ] && warn "$(m '防火牆或雲端安全群組要開放連接埠 {1}。' "$port")"
  return 0
}

# script_ok DIR: DIR/kanade.sh, as downloaded, is a whole script: its checksum matches the release's
# SHA256SUMS where that lists it (releases from v0.1.12 on), and bash can read it.
script_ok() {
  local dir="$1"
  [ -s "$dir/SHA256SUMS" ] || fetch "$(release_url SHA256SUMS)" "$dir/SHA256SUMS" >/dev/null 2>&1 || true
  if [ -s "$dir/SHA256SUMS" ] && grep -q ' kanade.sh$' "$dir/SHA256SUMS"; then
    (cd "$dir" && grep ' kanade.sh$' SHA256SUMS | sha256sum -c --status) || return 1
  fi
  script_whole "$dir/kanade.sh"
}

# script_whole FILE: bash can read FILE, and it runs to the end (the last line calls main).
script_whole() {
  bash -n "$1" 2>/dev/null && grep -q '^main "\$@"' "$1"
}

# update_manager: kanade-manager becomes the release's script when it differs, without touching
# Kanade (already that version) or its service.
update_manager() {
  local tmp
  new_temp tmp
  if ! fetch "$(release_url kanade.sh)" "$tmp/kanade.sh" >/dev/null 2>&1; then
    warn "$(m '無法下載管理腳本，kanade-manager 沒有更新。')"
    return 1
  fi
  if ! script_ok "$tmp"; then
    warn "$(m '下載的管理腳本沒有通過檢查，kanade-manager 沒有更新。')"
    return 1
  fi
  if cmp -s "$tmp/kanade.sh" "$MANAGER_PATH"; then
    info "$(m 'kanade-manager 已是這個版本的腳本。')"
    return 0
  fi
  install_manager "$tmp/kanade.sh" && info "$(m '已更新 kanade-manager（Kanade 沒有變動，服務沒有重新啟動）。')"
}

# prune_update_backups keeps the 5 latest copies made before updates (review #161); manual backups
# and those made before a restore stay. The database is also copied to Drive every day.
prune_update_backups() {
  local old
  old=$(ls -1t "$DATA_DIR/backups"/before-v*.sqlite 2>/dev/null | tail -n +6)
  [ -n "$old" ] || return 0
  while IFS= read -r f; do rm -f "$f"; done <<<"$old"
}

# proxy_hint: an installation behind a proxy on this machine that does not say which one counts
# every client as one for the login throttle (the setting is new in 0.1.24, review #148).
proxy_hint() {
  local listen
  listen=$(setting listen)
  case "${listen%:*}" in
  127.* | localhost | "[::1]") ;;
  *) return 0 ;;
  esac
  [ -n "$(setting trusted_proxy)" ] && return 0
  warn "$(m '沒有設定前面的代理：所有登入都算同一個來源，一個人猜錯幾次密碼就會擋住所有人。請執行 kanade-manager config 選「修改信任的代理」。')"
}

do_update() {
  check_root
  require_installed
  detect_arch
  detect_init
  need_tools
  ask_proxy
  WANT_VERSION="${KANADE_VERSION:-latest}"
  local current latest
  current=$(installed_version)
  latest="$WANT_VERSION"
  if [ "$WANT_VERSION" = "latest" ]; then
    latest=$(latest_version)
    [ -n "$latest" ] || die "$(m '查不到最新版本，請檢查網路或換一個代理。')"
  fi
  info "$(m '目前版本：{1}；可用版本：{2}' "$current" "$latest")"
  if [ "$current" = "$latest" ] && ! confirm "$(m '已是這個版本，仍要重新安裝嗎？')" n; then
    update_manager
    return 0
  fi
  warn "$(m '更新會重新啟動服務：播放中的歌會中斷；下載中的任務會在重新啟動後繼續，做種中的任務會結束。')"
  confirm "$(m '繼續更新嗎？')" y || return 0

  local tmp backup got
  new_temp tmp
  download_release "$tmp"
  got=$("$tmp/kanade" version 2>/dev/null | awk '{print $2}')
  [ "$got" = "$latest" ] || die "$(m '下載到的程式是 {1}，不是 {2}，沒有更新。剛發佈新版時 GitHub 可能還在提供舊的檔案，請過幾分鐘再試。' "${got:-?}" "$latest")"
  fetch "$(release_url kanade.sh)" "$tmp/kanade.sh" >/dev/null 2>&1 || true

  # Every step is checked (review #69). The new program goes next to the old one first, on the
  # same file system, so switching to it is a rename.
  rm -f "$BIN.new"
  if ! install -m 755 "$tmp/kanade" "$BIN.new"; then
    rm -f "$BIN.new"
    die "$(m '無法寫入 {1}.new（磁碟空間不足？），沒有更新。' "$BIN")"
  fi
  { mkdir -p "$DATA_DIR/backups" && chown "$RUN_USER:$RUN_USER" "$DATA_DIR/backups"; } || {
    rm -f "$BIN.new"
    die "$(m '無法建立 {1}/backups，沒有更新。' "$DATA_DIR")"
  }

  if ! stop_service; then
    rm -f "$BIN.new"
    service_start
    die "$(m '無法停止服務，沒有更新。')"
  fi
  # The copy is made with the service stopped (review #255): should the new version fail after
  # upgrading the database, it is put back as it was, nothing written since lost.
  backup="$DATA_DIR/backups/before-$latest-$(date +%Y%m%d-%H%M%S).sqlite"
  if ! kanade backup "$backup" >/dev/null; then
    rm -f "$BIN.new"
    service_start
    die "$(m '更新前備份資料庫失敗，沒有更新；服務已用 {1} 重新啟動。' "$current")"
  fi
  info "$(m '已備份資料庫：{1}' "$backup")"
  prune_update_backups
  # The old program stays as kanade.old (a hard link where the file system has them) until the new
  # one answers as the version asked for.
  rm -f "$BIN.old"
  if ! { ln "$BIN" "$BIN.old" 2>/dev/null || cp -p "$BIN" "$BIN.old"; } || ! mv -f "$BIN.new" "$BIN"; then
    rm -f "$BIN.new"
    service_start
    die "$(m '無法替換程式（磁碟空間不足？），沒有更新；服務已用 {1} 重新啟動。' "$current")"
  fi
  if service_start && wait_up && serving && [ "$(installed_version)" = "$latest" ]; then
    rm -f "$BIN.old"
    info "$(m '已更新到 {1}。' "$latest")"
    proxy_hint
    if [ ! -s "$tmp/kanade.sh" ]; then
      warn "$(m '無法下載這個版本的管理腳本，kanade-manager 沒有更新；之後可再執行 kanade-manager update。')"
    elif ! install_manager "$tmp/kanade.sh"; then
      warn "$(m 'kanade-manager 仍是原本的版本；之後可再執行 kanade-manager update。')"
    fi
    return 0
  fi
  error "$(m '新版本沒有正常啟動，退回 {1}。' "$current")"
  # Rolling back is checked like updating (review #91): the new program must have stopped before
  # the old one goes back, and what answers afterwards must be the old one.
  if ! stop_service; then
    error "$(m '無法停止服務，沒有退回：{1} 仍是 {2}，舊的程式在 {1}.old。請先執行 kanade-manager stop，再執行 mv -f {1}.old {1}；新版本若已升級資料庫，再執行 kanade-manager restore 選 {3}，最後啟動。' "$BIN" "$latest" "$(basename "$backup")")"
    return 1
  fi
  # The new version may have upgraded the database before it failed (review #255): the old one
  # cannot read it then. The database goes back to the copy made before the update, the one the
  # new version left kept beside it. The new program, still at $BIN, reads which schema each has.
  local now was aside="" restored=0
  now=$(as_service "$BIN" schema "$DATA_DIR/db.sqlite" 2>/dev/null) || now=""
  was=$(as_service "$BIN" schema "$backup" 2>/dev/null) || was=""
  case "$now" in '' | *[!0-9]*) now="" ;; esac
  case "$was" in '' | *[!0-9]*) was="" ;; esac
  if [ -n "$now" ] && [ -n "$was" ] && [ "$now" -gt "$was" ]; then
    aside="$DATA_DIR/backups/failed-$latest-$(date +%Y%m%d-%H%M%S).sqlite"
    if ! put_back_db "$backup" "$aside"; then
      error "$(m '新版本已把資料庫升級（schema {1} → {2}），{3} 無法使用它，但換回更新前的備份失敗（磁碟空間不足？），所以沒有退回：{4} 仍是 {5}，舊的程式在 {4}.old。請在服務停止時執行 mv -f {4}.old {4}，再執行 kanade-manager restore 選 {6}。' "$was" "$now" "$current" "$BIN" "$latest" "$(basename "$backup")")"
      return 1
    fi
    restored=1
  fi
  if ! mv -f "$BIN.old" "$BIN"; then
    error "$(m '無法放回舊的程式（{1}.old），請手動處理。資料庫更新前的備份在 {2}。' "$BIN" "$backup")"
    return 1
  fi
  if [ "$restored" = 1 ]; then
    warn "$(m '新版本已把資料庫升級（schema {1} → {2}），{3} 無法使用它：已換回更新前的備份。新版本留下的資料庫另存為 {4}。' "$was" "$now" "$current" "$aside")"
  elif [ -z "$now" ] || [ -z "$was" ]; then
    warn "$(m '無法確認新版本有沒有升級資料庫。若 {1} 啟動後顯示資料庫的錯誤，請執行 kanade-manager restore 選 {2}。' "$current" "$(basename "$backup")")"
  fi
  if service_start && wait_up && serving && [ "$(installed_version)" = "$current" ]; then
    warn "$(m '已退回 {1} 並重新啟動。資料庫更新前的備份在 {2}。' "$current" "$backup")"
  else
    error "$(m '放回 {1} 後，無法確認服務正以它運行，請用 kanade-manager log 查看記錄。資料庫更新前的備份在 {2}。' "$current" "$backup")"
  fi
  return 1
}

# put_back_db FILE ASIDE: with the service stopped, the database becomes FILE again; the files it
# was (the database and its write-ahead log) are copied to ASIDE first. Nothing changes until
# both copies are made (review #69).
put_back_db() {
  local file=$1 aside=$2 next="$DATA_DIR/db.sqlite.restore" f
  rm -f "$next"
  if ! install -m 600 -o "$RUN_USER" -g "$RUN_USER" "$file" "$next" || ! cmp -s "$file" "$next"; then
    rm -f "$next"
    return 1
  fi
  for f in "" -wal -shm; do
    [ -e "$DATA_DIR/db.sqlite$f" ] || continue
    if ! cp -p "$DATA_DIR/db.sqlite$f" "$aside$f"; then
      rm -f "$next" "$aside" "$aside-wal" "$aside-shm"
      return 1
    fi
  done
  mv -f "$next" "$DATA_DIR/db.sqlite" || {
    rm -f "$next"
    return 1
  }
  # The write-ahead log belonged to the database just replaced.
  rm -f "$DATA_DIR/db.sqlite-wal" "$DATA_DIR/db.sqlite-shm"
}

# What Kanade itself makes in the data directory (internal/config, internal/db), which uninstalling
# with DELETE removes. Everything else there is kept, whatever it is: storage locations, which the
# storage page proposes there (data/library), sources, a NAS mounted there, files put in imports/
# (review #326). A name missing here is left behind; one that is not Kanade's would take music along.
OWN_DATA=(db.sqlite db.sqlite-wal db.sqlite-shm db.sqlite-journal db.sqlite.restore config.json config.json.tmp
  kanade.lock staging downloads cache thumbs lite aria2 logs backups models)

# places: where the library's music is, a line for each place. Fails when Kanade cannot tell.
places() {
  local list kind mode songs name path where
  list=$(kanade places 2>/dev/null) || return 1
  [ -n "$list" ] || echo "  $(m '（曲庫還沒有歌曲）')"
  while IFS=$'\t' read -r kind mode songs name path; do
    [ -n "$kind" ] || continue
    where=$name
    [ -n "$path" ] && where="$(m '{1}（{2}）' "$name" "$path")"
    [ "$mode" = "source" ] && where="$(m '{1}，只讀來源' "$where")"
    echo "  $(m '{1}：{2} 首' "$where" "$songs")"
  done <<<"$list"
}

# others_data: what is in the data directory that is not Kanade's own, one path a line; a storage
# location (its .kanade-store file) further down by its own path.
others_data() {
  local p name own marks
  while IFS= read -r -d '' p; do
    name=${p##*/}
    marks=$(find "$p" -name .kanade-store -type f 2>/dev/null | sed 's|/\.kanade-store$||')
    for own in "${OWN_DATA[@]}"; do
      [ "$name" = "$own" ] && [ -z "$marks" ] && continue 2
    done
    [ "$name" = "imports" ] && [ -z "$(find "$p" ! -type d -print 2>/dev/null | head -n 1)" ] && continue
    printf '%s\n' "${marks:-$p}"
  done < <(find "$DATA_DIR" -mindepth 1 -maxdepth 1 -print0 2>/dev/null)
}

# remove_own_data: DELETE. Kanade's own things in the data directory go; the directory too when
# nothing else is in it.
remove_own_data() {
  local name p
  for name in "${OWN_DATA[@]}"; do
    p="${DATA_DIR:?}/$name"
    [ -d "$p" ] && [ -n "$(find "$p" -name .kanade-store -type f 2>/dev/null | head -n 1)" ] && continue
    rm -rf "$p"
  done
  [ -d "$DATA_DIR/imports" ] && find "$DATA_DIR/imports" -depth -type d -empty -delete 2>/dev/null
  rmdir "$DATA_DIR" 2>/dev/null
  return 0
}

do_uninstall() {
  check_root
  require_installed
  detect_init
  warn "$(m '這會停止並移除 Kanade 的程式與服務。音樂會留在原處：')"
  places || echo "  $(m '（「設定 → 音樂存放」列出的位置）')"
  confirm "$(m '確定要解除安裝嗎？')" n || return 0
  service_stop
  remove_service
  rm -f "$BIN" "$BIN.old" "$MANAGER_PATH"
  remove_static
  local others p
  if [ -d "$DATA_DIR" ]; then
    others=$(others_data)
    warn "$(m '資料目錄 {1} 有資料庫（帳號、曲庫、雲端的授權）、備份、設定，和還沒匯入的下載與上傳。' "$DATA_DIR")"
    if [ -n "$others" ]; then
      echo "$(m '裡面還有這些，不會一起刪除：')"
      while IFS= read -r p; do
        echo "  $(m '{1}（{2} 個檔案，{3}）' "$p" "$(find "$p" -type f ! -name .kanade-store 2>/dev/null | wc -l | tr -d ' ')" "$(du -sh "$p" 2>/dev/null | awk '{print $1}')")"
      done <<<"$others"
    fi
    if [ "$(ask "$(m '要刪除 Kanade 的資料嗎？確定刪除請輸入 DELETE')" "")" = "DELETE" ]; then
      remove_own_data
      if [ -n "$others" ] && [ -d "$DATA_DIR" ]; then
        warn "$(m '上面列出的檔案還在。連它們也刪除的話，裡面的音樂無法復原。')"
        [ "$(ask "$(m '要保留請直接按 Enter；確定連音樂一起刪除請輸入 DELETE MUSIC')" "")" = "DELETE MUSIC" ] && rm -rf "${DATA_DIR:?}"
      fi
    fi
  fi
  rmdir "$INSTALL_DIR" 2>/dev/null
  rm -f "$STATE_FILE" "$(lang_file)"
  rmdir "$(dirname "$STATE_FILE")" 2>/dev/null
  if [ ! -d "$DATA_DIR" ] && id "$RUN_USER" >/dev/null 2>&1; then # else what is left is its
    userdel "$RUN_USER" 2>/dev/null || deluser "$RUN_USER" 2>/dev/null
  fi
  info "$(m '已解除安裝。')"
  if [ -e "$DATA_DIR/db.sqlite" ]; then
    echo "$(m '資料保留在 {1}；重新安裝到同一個位置時會繼續使用。' "$DATA_DIR")"
  elif [ -d "$DATA_DIR" ]; then
    echo "$(m '音樂和其他檔案保留在 {1}（要用 root 查看）。' "$DATA_DIR")"
  fi
  return 0
}

do_status() {
  require_installed
  detect_init
  line
  echo "$(m '版本：{1}' "$(installed_version)")"
  echo "$(m '位置：{1}（資料 {2}，{3}）' "$INSTALL_DIR" "$DATA_DIR" "$(du -sh "$DATA_DIR" 2>/dev/null | awk '{print $1}')")"
  echo "$(m '公開網址：{1}' "$(setting public_url)")"
  echo "$(m '監聽：{1}' "$(setting listen)")"
  echo "$(m '服務管理：{1}' "$INIT_TYPE")"
  if autostart_enabled; then
    echo "$(m '開機自動啟動：已開啟（{1}）' "$(autostart_name)")"
  else
    echo "$(m '開機自動啟動：已關閉')"
  fi
  if running; then
    if [ "$(curl -s -o /dev/null -w '%{http_code}' --max-time 3 "$(local_url)/api/v1/passkeys/available")" = "200" ]; then
      echo "$(m '狀態：{1}' "$(tint "$GREEN" "$(m '執行中')")")"
    else
      echo "$(m '狀態：{1}' "$(tint "$YELLOW" "$(m '執行中，但沒有回應')")")"
    fi
  else
    echo "$(m '狀態：{1}' "$(tint "$RED" "$(m '已停止')")")"
  fi
  local a f
  a=$(setting aria2)
  f=$(ffmpeg_path)
  [ -n "$a" ] || a="$(m '沒有（BitTorrent 下載停用；可用 kanade-manager tools 安裝）')"
  [ -n "$f" ] || f="$(m '沒有（轉檔與 CUE 切割停用；可用 kanade-manager tools 安裝）')"
  echo "$(m 'aria2：{1}' "$a")"
  echo "$(m 'FFmpeg：{1}' "$f")"
  line
}

do_start() {
  check_root
  require_installed
  detect_init
  if running; then
    info "$(m '已在執行。')"
    return 0
  fi
  service_start
  wait_up && info "$(m '已啟動：{1}/app/' "$(setting public_url)")" || warn "$(m '啟動後沒有回應，請查看記錄。')"
}

do_stop() {
  check_root
  require_installed
  detect_init
  service_stop
  info "$(m '已停止。')"
}

do_restart() {
  check_root
  require_installed
  detect_init
  service_stop
  service_start
  wait_up && info "$(m '已重新啟動。')" || warn "$(m '重新啟動後沒有回應，請查看記錄。')"
}

# do_autostart [on|off]: whether the service starts when the machine boots; without an argument,
# says how it is and offers to change it.
do_autostart() {
  check_root
  require_installed
  detect_init
  local want="${1:-}"
  if [ "$INIT_TYPE" = none ] && ! command -v crontab >/dev/null 2>&1; then
    warn "$(m '這台機器沒有 systemd、OpenRC、SysV 或 cron，無法設定開機自動啟動；請用這台機器（或容器平台）的方式在開機時執行 kanade-manager start。')"
    return 1
  fi
  if [ -z "$want" ]; then
    if autostart_enabled; then
      echo "$(m '開機自動啟動：已開啟（{1}）' "$(autostart_name)")"
      confirm "$(m '要關閉開機自動啟動嗎？')" n && want=off
    else
      echo "$(m '開機自動啟動：已關閉（{1}）' "$(autostart_name)")"
      confirm "$(m '要開啟開機自動啟動嗎？')" y && want=on
    fi
    [ -n "$want" ] || return 0
  fi
  case "$want" in
  on)
    # The service's own file may be gone (removed by hand): written again first.
    if ! service_written; then
      write_service || die "$(m '無法建立服務。')"
    fi
    if autostart_on && autostart_enabled; then
      info "$(m '已開啟開機自動啟動（{1}）。' "$(autostart_name)")"
    else
      die "$(m '無法開啟開機自動啟動。')"
    fi
    ;;
  off)
    autostart_off
    if autostart_enabled; then
      die "$(m '無法關閉開機自動啟動。')"
    fi
    info "$(m '已關閉開機自動啟動。服務照常執行；機器重新開機後要自己啟動（kanade-manager start）。')"
    ;;
  *) die "$(m '用法：kanade-manager autostart [on|off]')" ;;
  esac
}

do_log() {
  require_installed
  local f="$DATA_DIR/logs/kanade.log"
  [ -f "$f" ] || die "$(m '還沒有記錄（{1}）。' "$f")"
  if [ "${1:-}" = "-f" ]; then
    tail -n 50 -f "$f"
  else
    tail -n 100 "$f"
    echo
    echo "$(m '（持續查看：kanade-manager log -f）')"
  fi
}

do_password() {
  check_root
  require_installed
  local name password
  name=$(ask "$(m '要重設哪個帳號的密碼')" "${1:-admin}")
  if confirm "$(m '隨機產生新密碼嗎？（選 n 自己輸入）')" y; then
    password=$(head -c 64 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 16)
  else
    read -r -s -p "$(m '新密碼（至少 10 個字元）: ')" password </dev/tty
    echo
  fi
  [ "${#password}" -ge 10 ] || die "$(m '密碼至少要 10 個字元。')"
  if printf '%s\n' "$password" | kanade user passwd "$name" >/dev/null; then
    info "$(m '已重設 {1} 的密碼，所有登入都已登出。' "$name")"
    echo "$(m '新密碼：{1}' "$password")"
  else
    die "$(m '重設失敗（帳號 {1} 存在嗎？）。' "$name")"
  fi
}

do_backup() {
  check_root
  require_installed
  local dir="$DATA_DIR/backups" file
  mkdir -p "$dir"
  chown "$RUN_USER:$RUN_USER" "$dir"
  file="$dir/kanade-$(date +%Y%m%d-%H%M%S).sqlite"
  kanade backup "$file" >/dev/null || die "$(m '備份失敗。')"
  [ -f "$DATA_DIR/config.json" ] && cp -p "$DATA_DIR/config.json" "${file%.sqlite}.config.json"
  info "$(m '已備份：{1}' "$file")"
  echo "$(m '備份有帳號、曲庫與雲端的授權，不含音樂。音樂在：')"
  places || echo "  $(m '（「設定 → 音樂存放」列出的位置）')"
  echo "$(m '伺服器也會每天備份一份到「設定 → 音樂存放」選的位置（預設是 Google Drive 的 Kanade/backups），保留 14 份。')"
}

do_restore() {
  check_root
  require_installed
  detect_init
  local dir="$DATA_DIR/backups" i=0 choice file note first=""
  local -a files=()
  local listing
  listing=$(ls -1t "$dir"/*.sqlite 2>/dev/null) # newest first
  [ -n "$listing" ] || die "$(m '{1} 裡沒有備份。Google Drive 的 Kanade/backups 裡有每天的備份：下載一份放進 {1} 再執行一次。' "$dir")"
  echo "$(m '要用 Google Drive 上的備份（Kanade/backups，每天一份）：先下載放進 {1}。' "$dir")"
  while IFS= read -r f; do files+=("$f"); done <<<"$listing"
  for f in "${files[@]}"; do
    i=$((i + 1))
    case "$(basename "$f")" in
    failed-*) note="$(m '更新失敗的版本留下的，舊版本不能用')" ;;
    unread-*) note="$(m '還原前就無法讀取的')" ;;
    *) note="" first=${first:-$i} ;;
    esac
    echo "  $(m '{1}) {2}（{3}）{4}' "$i" "$(basename "$f")" "$(du -h "$f" | awk '{print $1}')" "${note:+  $note}")"
  done
  choice=$(ask "$(m '要還原哪一個')" "${first:-1}")
  case "$choice" in
  '' | *[!0-9]*) die "$(m '沒有這個選項。')" ;;
  esac
  file="${files[$((choice - 1))]:-}"
  [ "$choice" -ge 1 ] && [ -n "$file" ] || die "$(m '沒有這個選項。')"
  [ "$(head -c 15 "$file")" = "SQLite format 3" ] || die "$(m '{1} 不是 SQLite 資料庫，沒有還原。' "$(basename "$file")")"
  warn "$(m '還原會以 {1} 取代目前的資料庫；之後的變更（新匯入、播放記錄等）都會消失。目前的資料庫會先另存一份。' "$(basename "$file")")"
  confirm "$(m '確定還原嗎？')" n || return 0
  local now
  now="$dir/before-restore-$(date +%Y%m%d-%H%M%S).sqlite"
  if ! kanade backup "$now" >/dev/null 2>&1; then
    # It cannot be read: damaged, gone, or upgraded by a newer version, which is what restoring is
    # for. Its files are kept as they are.
    rm -f "$now"
    now="$dir/unread-$(date +%Y%m%d-%H%M%S).sqlite"
    warn "$(m '讀不了目前的資料庫（損壞、不見了，或由較新的版本升級過），改為原樣保留它的檔案。')"
    if ! stop_service; then
      service_start
      die "$(m '無法停止服務，沒有還原。')"
    fi
    if ! put_back_db "$file" "$now"; then
      service_start
      die "$(m '無法複製備份或保留目前的資料庫（磁碟空間不足？），沒有還原。')"
    fi
    restored_up "$([ -e "$now" ] && echo "$now")"
    return 0
  fi
  # Every step is checked, and the current database is left alone until the chosen one is in
  # place: copied next to it first, on the same file system, then renamed over it (review #69).
  local next="$DATA_DIR/db.sqlite.restore"
  rm -f "$next"
  if ! install -m 600 -o "$RUN_USER" -g "$RUN_USER" "$file" "$next" || ! cmp -s "$file" "$next"; then
    rm -f "$next"
    die "$(m '無法複製備份（磁碟空間不足？），沒有還原。')"
  fi
  if ! stop_service; then
    rm -f "$next"
    service_start
    die "$(m '無法停止服務，沒有還原。')"
  fi
  if ! mv -f "$next" "$DATA_DIR/db.sqlite"; then
    rm -f "$next"
    service_start
    die "$(m '無法替換資料庫，沒有還原；服務已用原本的資料庫重新啟動。')"
  fi
  # The write-ahead log belonged to the database just replaced.
  rm -f "$DATA_DIR/db.sqlite-wal" "$DATA_DIR/db.sqlite-shm"
  restored_up "$now"
}

# restored_up KEPT: starts the service on the restored database; KEPT is where the one before is ("":
# there was none).
restored_up() {
  if service_start && wait_up; then
    info "$(m '已還原並重新啟動。')"
  else
    warn "$(m '已還原，但服務沒有回應，請用 kanade-manager log 查看記錄。')"
  fi
  [ -z "$1" ] || echo "$(m '原本的資料庫存為 {1}。' "$1")"
}

do_config() {
  check_root
  require_installed
  detect_init
  local trusted
  echo "$(m '公開網址：{1}' "$(setting public_url)")"
  echo "$(m '監聽：{1}' "$(setting listen)")"
  trusted=$(setting trusted_proxy)
  [ -n "$trusted" ] || trusted="$(m '（無）')"
  echo "$(m '信任的代理：{1}' "$trusted")"
  echo
  echo "  $(m '1) 修改公開網址')"
  echo "  $(m '2) 修改監聽位址')"
  echo "  $(m '3) 修改信任的代理')"
  echo "  $(m '0) 返回')"
  local choice value key
  choice=$(ask "$(m '請選擇')" "0")
  case "$choice" in
  1) key=public_url value=$(ask "$(m '新的公開網址（例如 https://music.example.com）')" "$(setting public_url)") ;;
  2) key=listen value=$(ask "$(m '新的監聽位址（只給本機用 127.0.0.1:8080；對外 0.0.0.0:8080）')" "$(setting listen)") ;;
  3) key=trusted_proxy value=$(ask_trusted_proxy) ;;
  *) return 0 ;;
  esac
  kanade config set "$key" "$value" >/dev/null || return 1
  info "$(m '已修改。')"
  [ "$key" = "public_url" ] && echo "$(m '已連線 Google Drive 的話：重新導向 URI 可能也變了，重新啟動後到「設定 → 更換用戶端」查看，加到 Google Cloud 的 OAuth 用戶端。')"
  confirm "$(m '現在重新啟動套用嗎？')" y && do_restart
  return 0
}

# do_tools: aria2 and FFmpeg after the installation (declined then, or the packages had none).
do_tools() {
  check_root
  require_installed
  detect_arch
  detect_init
  need_tools
  local before
  before=$(missing_tools)
  if [ -z "$before" ]; then
    info "$(m 'aria2 和 FFmpeg 都有了：{1}、{2}' "$(aria2_path)" "$(ffmpeg_path)")"
    return 0
  fi
  install_deps
  [ "$(missing_tools)" = "$before" ] && return 0
  save_state # the proxy, when one was given
  install_manager # run from a newer script: a manager that knows the tools (status, uninstall)
  if running; then
    warn "$(m '重新啟動後才會用到：播放中的歌會中斷；下載中的任務會在重新啟動後繼續，做種中的任務會結束。')"
    confirm "$(m '現在重新啟動嗎？')" y && do_restart
  else
    info "$(m '下次啟動時會用到。')"
  fi
  return 0
}

# do_language [CODE]: which language this tool speaks from now on.
do_language() {
  local code
  if [ -n "${1:-}" ]; then
    code=$(lang_of "$1")
  else
    echo "  1) 繁體中文"
    echo "  2) 简体中文"
    echo "  3) English"
    echo "  4) 日本語"
    case "$(ask "$(m '請選擇')" "$KLANG")" in
    1 | zh-Hant) code=zh-Hant ;;
    2 | zh-Hans) code=zh-Hans ;;
    3 | en) code=en ;;
    4 | ja) code=ja ;;
    *) code="" ;;
    esac
  fi
  if [ -z "$code" ]; then
    warn "$(m '語言只能是 zh-Hant、zh-Hans、en 或 ja。')"
    return 1
  fi
  speak "$code"
  KEEP_LANG=$code
  if ! installed; then # kept when it is, from the same menu
    info "$(m '還沒有安裝 Kanade：這次先用這個語言，從選單安裝時會記住。')"
    return 0
  fi
  save_lang "$code" || die "$(m '無法寫入 {1}。' "$(lang_file)")"
  info "$(m '之後都用這個語言。')"
}

do_version() {
  if [ -f "$STATE_FILE" ] && [ ! -r "$STATE_FILE" ]; then
    echo "$(m '已安裝的版本：要用 sudo 才看得到（sudo kanade-manager version）')"
  elif installed; then
    echo "$(m '已安裝：{1}（{2}）' "$(installed_version)" "$INSTALL_DIR")"
  else
    echo "$(m '尚未安裝')"
  fi
  local latest
  latest=$(latest_version)
  [ -n "$latest" ] || latest="$(m '（查詢失敗）')"
  echo "$(m '最新版本：{1}' "$latest")"
}

usage() {
  cat <<EOF
$(m 'Kanade 管理腳本')

$(m '用法：kanade-manager [指令]   （不帶指令時顯示選單）')

  install     $(m '安裝')
  update      $(m '更新到最新版本（kanade-manager 一併更新）')
  uninstall   $(m '解除安裝')
  status      $(m '狀態')
  start       $(m '啟動')
  stop        $(m '停止')
  restart     $(m '重新啟動')
  log [-f]    $(m '查看記錄')
  autostart [on|off]
              $(m '開機自動啟動（不帶參數時顯示目前設定並詢問）')
  password    $(m '重設密碼')
  config      $(m '修改網址與監聽位址')
  backup      $(m '備份資料庫')
  restore     $(m '還原資料庫')
  tools       $(m '安裝 aria2 與 FFmpeg')
  language [zh-Hant|zh-Hans|en|ja]
              $(m '這個工具的語言')
  version     $(m '版本')
  help        $(m '說明')

  --lang zh-Hant|zh-Hans|en|ja
              $(m '只有這一次用這個語言')

$(m '專案：{1}' "https://github.com/$REPO")
EOF
}

menu() {
  while true; do
    echo
    line
    printf ' %s' "$(tint "$CYAN" "$(m 'Kanade 管理選單')")"
    if installed; then
      printf '   %s  ' "$(m '已安裝 {1}' "$(installed_version)")"
      detect_init
      if running; then echo "$(tint "$GREEN" "$(m '執行中')")"; else echo "$(tint "$RED" "$(m '已停止')")"; fi
    else
      echo "   $(m '尚未安裝')"
    fi
    line
    cat <<EOF
   1) $(m '安裝')
   2) $(m '更新')
   3) $(m '解除安裝')
   4) $(m '狀態')
   5) $(m '啟動')
   6) $(m '停止')
   7) $(m '重新啟動')
   8) $(m '查看記錄')
   9) $(m '重設密碼')
  10) $(m '修改網址與監聽位址')
  11) $(m '備份資料庫')
  12) $(m '還原資料庫')
  13) $(m '版本')
  14) $(m '安裝 aria2 與 FFmpeg')
  15) $(m '開機自動啟動')
  16) 語言 Language
   0) $(m '離開')
EOF
    line
    local choice
    choice=$(ask "$(m '請選擇')" "0")
    case "$choice" in
    1) (do_install) && load_state ;;
    2) (do_update) ;;
    3) (do_uninstall) && ! installed && return 0 ;;
    4) (do_status) ;;
    5) (do_start) ;;
    6) (do_stop) ;;
    7) (do_restart) ;;
    8) (do_log) ;;
    9) (do_password) ;;
    10) (do_config) ;;
    11) (do_backup) ;;
    12) (do_restore) ;;
    13) (do_version) ;;
    14) (do_tools) ;;
    15) (do_autostart) ;;
    16) do_language ;;
    0 | q | "") return 0 ;;
    *) warn "$(m '沒有這個選項。')" ;;
    esac
    [ -n "${KANADE_YES:-}" ] && return 0
  done
}

# ---- the other languages ----

# shellcheck disable=SC1112 # the ’ in English texts is meant
texts_en() {
  T=(
    ['無法建立暫存目錄。']='Could not make a temporary directory.'
    ['這個腳本只支援 Linux。']='This script only runs on Linux.'
    ['請用 root 執行（例如：sudo kanade-manager {1}）。']='Please run this as root (for example: sudo kanade-manager {1}).'
    ['目前只提供 amd64 和 arm64 的版本，這台機器是 {1}。可以從原始碼編譯：https://github.com/{2}']='Kanade is built for amd64 and arm64; this machine is {1}. You can build it from source: https://github.com/{2}'
    ['KANADE_INIT 只能是 systemd、openrc、sysv 或 none。']='KANADE_INIT must be systemd, openrc, sysv or none.'
    ['缺少：{1}。請先安裝後再執行。']='Missing:{1}. Please install and run this again.'
    ['下載 aria2 靜態版（約 6 MB）……']='Downloading a static build of aria2 (about 6 MB)…'
    ['下載 aria2 失敗。']='Could not download aria2.'
    ['aria2 校驗失敗（SHA-256 不符），沒有安裝。請重試，或換一個代理。']='aria2 was not installed: its SHA-256 checksum does not match. Try again, or use another proxy.'
    ['無法解開 aria2 的 zip 檔：需要 unzip、bsdtar 或 python3 其中之一。']='Could not unpack aria2’s zip file: this needs unzip, bsdtar or python3.'
    ['下載的 aria2 無法在這台機器執行。']='The downloaded aria2 does not run on this machine.'
    ['已安裝 aria2：{1}/tools/aria2/aria2c']='Installed aria2: {1}/tools/aria2/aria2c'
    ['{1} 所在的磁碟剩不到 600 MB，沒有下載 FFmpeg。']='FFmpeg was not downloaded: the disk with {1} has less than 600 MB free.'
    ['下載 FFmpeg {1} 靜態版（約 150 MB）……']='Downloading a static build of FFmpeg {1} (about 150 MB)…'
    ['下載 FFmpeg 失敗。']='Could not download FFmpeg.'
    ['FFmpeg 校驗失敗（SHA-256 不符），沒有安裝。請重試，或換一個代理。']='FFmpeg was not installed: its SHA-256 checksum does not match. Try again, or use another proxy.'
    ['解壓縮 FFmpeg……']='Unpacking FFmpeg…'
    ['無法解壓縮 FFmpeg：需要 xz 或 python3。']='Could not unpack FFmpeg: this needs xz or python3.'
    ['下載的 FFmpeg 無法在這台機器執行（需要 glibc 2.28 以上）。']='The downloaded FFmpeg does not run on this machine (it needs glibc 2.28 or later).'
    ['已安裝 FFmpeg：{1}/tools/ffmpeg/bin/ffmpeg']='Installed FFmpeg: {1}/tools/ffmpeg/bin/ffmpeg'
    ['Kanade 用 aria2 下載 BitTorrent，用 FFmpeg 轉檔與切割 CUE 整軌；沒有也能執行，只是少了這些功能。']='Kanade uses aria2 for BitTorrent downloads, and FFmpeg to convert files and split CUE disc images. It works without them, just without those features.'
    ['要用系統的套件管理員安裝{1} 嗎？']='Install{1} with the system’s package manager?'
    ['套件管理員裝不了 {1}。']='The package manager could not install {1}.'
    ['可以改用 GitHub 上的靜態版（Kanade 開發時用的同一版），裝在 {1}/tools，解除安裝時一併移除。']='There are static builds on GitHub, the ones Kanade is developed with. They go in {1}/tools and are removed when you uninstall.'
    ['FFmpeg 要下載約 150 MB，裝好後佔約 330 MB。']='FFmpeg is a download of about 150 MB and takes about 330 MB installed.'
    ['要下載{1} 的靜態版嗎？']='Download static builds of{1}?'
    ['沒有 aria2c：BitTorrent 下載會停用。之後可以用 kanade-manager tools 安裝。']='No aria2c: BitTorrent downloads are off. You can install it later with kanade-manager tools.'
    ['沒有 FFmpeg：APE、WAV、整軌 CUE 等檔案會等到裝了 FFmpeg 再處理。之後可以用 kanade-manager tools 安裝。']='No FFmpeg: APE, WAV, CUE disc images and the like wait until it is installed. You can install it later with kanade-manager tools.'
    ['還沒有安裝 Kanade（找不到 {1}）。']='Kanade is not installed yet (there is no {1}).'
    ['前面是哪一種代理？']='Which proxy is in front?'
    ['Kanade 用它分辨登入來自哪裡：選錯時，別人可以假冒來源不斷猜密碼；不選時，所有人算同一個來源，']='Kanade uses this to tell where a sign-in comes from. With the wrong one, someone can fake their address and keep guessing passwords;'
    ['一個人猜錯幾次密碼就會讓所有人 15 分鐘內無法用密碼登入。']='with none, everyone counts as one, and a few wrong passwords from one person lock password sign-in for all for 15 minutes.'
    ['1) Cloudflare：Cloudflare Tunnel，或經 Cloudflare 代理（橘色雲朵）到這台的 Nginx、Caddy']='1) Cloudflare: Cloudflare Tunnel, or Cloudflare’s proxy (the orange cloud) to Nginx or Caddy on this machine'
    ['2) 這台機器上的 Nginx、Caddy 等（前面沒有 Cloudflare）']='2) Nginx, Caddy or the like on this machine (no Cloudflare in front)'
    ['3) 其他或不確定（之後可用 kanade-manager config 設定）']='3) Something else, or not sure (you can set it later with kanade-manager config)'
    ['請選擇']='Choose'
    ['下載失敗，{1} 秒後重試……']='The download failed. Trying again in {1} seconds…'
    ['在中國大陸連 GitHub 較慢時，可以用代理（https 開頭、/ 結尾，例如 https://ghproxy.net/）。']='Where GitHub is slow, as in mainland China, you can use a proxy (starts with https, ends with /, such as https://ghproxy.net/).'
    ['GitHub 代理（不用就直接按 Enter）']='GitHub proxy (press Enter for none)'
    ['代理位址要以 https:// 開頭。']='The proxy’s address must start with https://.'
    ['下載 {1} ……']='Downloading {1}…'
    ['下載失敗：{1}']='Could not download {1}'
    ['下載校驗檔失敗。']='Could not download the checksums.'
    ['檔案校驗失敗（SHA-256 不符），已停止。請重試，或換一個代理。']='Stopped: the file’s SHA-256 checksum does not match. Try again, or use another proxy.'
    ['解壓縮失敗。']='Could not unpack the file.'
    ['壓縮檔裡沒有 kanade。']='There is no kanade in the archive.'
    ['下載的程式無法在這台機器執行。']='The downloaded program does not run on this machine.'
    ['下載的管理腳本沒有通過檢查，kanade-manager 沒有更新。']='kanade-manager was not updated: the downloaded script did not pass its checks.'
    ['這個腳本不完整，kanade-manager 沒有更新。']='kanade-manager was not updated: this script is not complete.'
    ['沒有安裝 kanade-manager：請把這個腳本存成檔案再執行（curl … -o kanade.sh && sudo bash kanade.sh）。']='kanade-manager was not installed: save this script to a file and run that (curl … -o kanade.sh && sudo bash kanade.sh).'
    ['這台機器沒有 systemd、OpenRC 或 SysV。要加一個 @reboot 排程，開機時自動啟動嗎？']='This machine has no systemd, OpenRC or SysV. Add an @reboot cron job to start Kanade at boot?'
    ['SysV（{1}/{2}）']='SysV ({1}/{2})'
    ['60 秒內沒有停止，強制結束。']='It did not stop within 60 seconds; ending it now.'
    ['還在啟動（可能正在升級資料庫），繼續等…']='Still starting (it may be upgrading the database); waiting…'
    ['Kanade 已安裝在 {1}（{2}）。要更新請選「更新」。']='Kanade is already installed in {1} ({2}). To update it, choose “Update”.'
    ['安裝 Kanade']='Install Kanade'
    ['程式與資料：{1}（資料在 {2}）']='Program and data: {1} (the data in {2})'
    ['服務管理：{1}；以系統帳號 {2} 執行']='Service manager: {1}; runs as the system account {2}'
    ['安裝位置']='Install location'
    ['安裝位置要用絕對路徑。']='The install location must be an absolute path.'
    ['安裝位置不能有引號、反斜線、$、%、` 或控制字元（空白、括號和中文都可以）。']='The install location cannot have quotes, backslashes, $, %, ` or control characters (spaces, brackets and letters of any language are fine).'
    ['Kanade 怎麼被連到？']='How will Kanade be reached?'
    ['1) 透過網域：Cloudflare Tunnel、Nginx、Caddy 等反向代理（建議）']='1) Through a domain: a reverse proxy such as Cloudflare Tunnel, Nginx or Caddy (recommended)'
    ['只在本機監聽，由代理提供 https。passkey 需要 https 網域。']='Listens on this machine only; the proxy provides https. Passkeys need an https domain.'
    ['2) 直接用 IP 和連接埠']='2) Directly, by IP address and port'
    ['連 Google Drive 時要多一步（授權後把瀏覽器的網址貼回）；密碼以未加密的 http 傳送，也不能用 passkey。']='Connecting Google Drive takes one more step (pasting back the browser’s address); passwords travel over unencrypted http, and passkeys do not work.'
    ['連接埠']='Port'
    ['連接埠要是數字。']='The port must be a number.'
    ['公開網址（例如 https://music.example.com）']='Public address (such as https://music.example.com)'
    ['請用 KANADE_PUBLIC_URL 指定公開網址。']='Please set the public address with KANADE_PUBLIC_URL.'
    ['連接埠 {1} 已被其他程式使用，請換一個。']='Port {1} is in use by another program. Please choose another.'
    ['管理員帳號']='Administrator’s username'
    ['下載的管理腳本沒有通過檢查，kanade-manager 不更新。']='kanade-manager will not be updated: the downloaded script did not pass its checks.'
    ['無法建立系統帳號 {1}。']='Could not create the system account {1}.'
    ['無法建立 {1}。']='Could not create {1}.'
    ['無法寫入 {1}（磁碟空間不足？）。']='Could not write {1} (is the disk full?).'
    ['無法設定 {1} 的權限。']='Could not set the permissions of {1}.'
    ['設定監聽位址失敗。']='Could not set the listening address.'
    ['設定公開網址失敗。']='Could not set the public address.'
    ['設定代理失敗。']='Could not set the proxy.'
    ['找到原有的資料（{1}），沿用其中的曲庫與帳號。']='Found existing data ({1}); its library and accounts will be used.'
    ['建立管理員失敗：{1}']='Could not create the administrator: {1}'
    ['無法寫入 {1}。']='Could not write {1}.'
    ['無法建立服務。']='Could not create the service.'
    ['啟動服務……']='Starting the service…'
    ['Kanade {1} 安裝完成，已在執行。']='Kanade {1} is installed and running.'
    ['Kanade 已安裝，但 30 秒內沒有回應；請用 kanade-manager log 查看記錄。']='Kanade is installed, but did not answer within 30 seconds; see its log with kanade-manager log.'
    ['網址：{1}/app/']='Address: {1}/app/'
    ['本機：{1}/app/（請把網域的反向代理指到這裡）']='On this machine: {1}/app/ (point your domain’s reverse proxy here)'
    ['帳號：{1}']='Username: {1}'
    ['密碼：{1}']='Password: {1}'
    ['帳號：沿用原有的帳號（忘了密碼可以用 kanade-manager password 重設）']='Accounts: the ones from before (forgot the password? Reset it with kanade-manager password)'
    ['資料：{1}']='Data: {1}'
    ['開機自動啟動：已開啟（{1}）']='Start at boot: on ({1})'
    ['開機自動啟動：沒有設定（可用 kanade-manager autostart 開啟）']='Start at boot: not set up (turn it on with kanade-manager autostart)'
    ['下一步：']='What is next:'
    ['1. 用上面的帳號登入，到「設定 → 音樂存放」選擇音樂要放在哪裡：Google Drive、OneDrive、R2／S3，']='1. Sign in with the account above and choose where your music goes in “Settings → Music storage”: Google Drive, OneDrive, R2/S3,'
    ['或這台伺服器上的資料夾。']='or a folder on this server.'
    ['用 IP 連線 Google Drive 時，授權後瀏覽器會停在打不開的 localhost 頁面，把那個網址貼回 Kanade 就完成了。']='When you connect Google Drive over an IP address, the browser ends on a localhost page that does not open; paste its address back into Kanade to finish.'
    ['2. 設好 https 網域（kanade-manager config 修改公開網址）後，可以在「設定 → 帳號」改用 passkey。']='2. Once you have an https domain (change the public address with kanade-manager config), you can switch to a passkey in “Settings → Account”.'
    ['2. 登入後可以在「設定 → 帳號」改用 passkey。']='2. After signing in, you can switch to a passkey in “Settings → Account”.'
    ['這組密碼只顯示這一次；忘了可以用 kanade-manager password 重設。']='This password is shown only this once; if you lose it, reset it with kanade-manager password.'
    ['之後輸入 kanade-manager 開啟管理選單。']='From now on, kanade-manager opens this menu.'
    ['防火牆或雲端安全群組要開放連接埠 {1}。']='Open port {1} in your firewall or cloud security group.'
    ['無法下載管理腳本，kanade-manager 沒有更新。']='kanade-manager was not updated: its script could not be downloaded.'
    ['kanade-manager 已是這個版本的腳本。']='kanade-manager is already this version’s script.'
    ['已更新 kanade-manager（Kanade 沒有變動，服務沒有重新啟動）。']='Updated kanade-manager (Kanade itself is unchanged and was not restarted).'
    ['沒有設定前面的代理：所有登入都算同一個來源，一個人猜錯幾次密碼就會擋住所有人。請執行 kanade-manager config 選「修改信任的代理」。']='The proxy in front is not set: every sign-in counts as coming from one place, so a few wrong passwords from one person lock everyone out. Run kanade-manager config and choose “Change the trusted proxy”.'
    ['查不到最新版本，請檢查網路或換一個代理。']='Could not find the latest version. Check the network, or use another proxy.'
    ['目前版本：{1}；可用版本：{2}']='Current version: {1}; available: {2}'
    ['已是這個版本，仍要重新安裝嗎？']='This version is already installed. Install it again?'
    ['更新會重新啟動服務：播放中的歌會中斷；下載中的任務會在重新啟動後繼續，做種中的任務會結束。']='Updating restarts the service: songs that are playing stop, downloads go on after the restart, and seeding ends.'
    ['繼續更新嗎？']='Go on with the update?'
    ['下載到的程式是 {1}，不是 {2}，沒有更新。剛發佈新版時 GitHub 可能還在提供舊的檔案，請過幾分鐘再試。']='Not updated: the downloaded program is {1}, not {2}. Right after a release GitHub may still serve the old files; try again in a few minutes.'
    ['無法寫入 {1}.new（磁碟空間不足？），沒有更新。']='Not updated: could not write {1}.new (is the disk full?).'
    ['無法建立 {1}/backups，沒有更新。']='Not updated: could not create {1}/backups.'
    ['無法停止服務，沒有更新。']='Not updated: could not stop the service.'
    ['更新前備份資料庫失敗，沒有更新；服務已用 {1} 重新啟動。']='Not updated: could not back up the database first. The service was started again with {1}.'
    ['已備份資料庫：{1}']='Backed up the database: {1}'
    ['無法替換程式（磁碟空間不足？），沒有更新；服務已用 {1} 重新啟動。']='Not updated: could not replace the program (is the disk full?). The service was started again with {1}.'
    ['已更新到 {1}。']='Updated to {1}.'
    ['無法下載這個版本的管理腳本，kanade-manager 沒有更新；之後可再執行 kanade-manager update。']='kanade-manager was not updated: this version’s script could not be downloaded. You can run kanade-manager update again later.'
    ['kanade-manager 仍是原本的版本；之後可再執行 kanade-manager update。']='kanade-manager is still the version it was; you can run kanade-manager update again later.'
    ['新版本沒有正常啟動，退回 {1}。']='The new version did not start properly; going back to {1}.'
    ['無法停止服務，沒有退回：{1} 仍是 {2}，舊的程式在 {1}.old。請先執行 kanade-manager stop，再執行 mv -f {1}.old {1}；新版本若已升級資料庫，再執行 kanade-manager restore 選 {3}，最後啟動。']='Did not go back: could not stop the service. {1} is still {2}; the old program is {1}.old. Run kanade-manager stop, then mv -f {1}.old {1}; if the new version has upgraded the database, run kanade-manager restore and choose {3}; then start it.'
    ['新版本已把資料庫升級（schema {1} → {2}），{3} 無法使用它，但換回更新前的備份失敗（磁碟空間不足？），所以沒有退回：{4} 仍是 {5}，舊的程式在 {4}.old。請在服務停止時執行 mv -f {4}.old {4}，再執行 kanade-manager restore 選 {6}。']='Did not go back: the new version has upgraded the database (schema {1} → {2}), which {3} cannot use, and putting back the copy made before the update failed (is the disk full?). {4} is still {5}; the old program is {4}.old. With the service stopped, run mv -f {4}.old {4}, then kanade-manager restore and choose {6}.'
    ['無法放回舊的程式（{1}.old），請手動處理。資料庫更新前的備份在 {2}。']='Could not put the old program back ({1}.old); please do it by hand. The copy of the database from before the update is {2}.'
    ['新版本已把資料庫升級（schema {1} → {2}），{3} 無法使用它：已換回更新前的備份。新版本留下的資料庫另存為 {4}。']='The new version had upgraded the database (schema {1} → {2}), which {3} cannot use, so the copy made before the update is back in place. The database the new version left is kept as {4}.'
    ['無法確認新版本有沒有升級資料庫。若 {1} 啟動後顯示資料庫的錯誤，請執行 kanade-manager restore 選 {2}。']='Could not tell whether the new version upgraded the database. If {1} starts with a database error, run kanade-manager restore and choose {2}.'
    ['已退回 {1} 並重新啟動。資料庫更新前的備份在 {2}。']='Went back to {1} and started it again. The copy of the database from before the update is {2}.'
    ['放回 {1} 後，無法確認服務正以它運行，請用 kanade-manager log 查看記錄。資料庫更新前的備份在 {2}。']='{1} was put back, but it could not be confirmed that the service runs it; see its log with kanade-manager log. The copy of the database from before the update is {2}.'
    ['（曲庫還沒有歌曲）']='(the library has no songs yet)'
    ['{1}（{2}）']='{1} ({2})'
    ['{1}，只讀來源']='{1}, read-only source'
    ['{1}：{2} 首']='{1}: {2} song(s)'
    ['這會停止並移除 Kanade 的程式與服務。音樂會留在原處：']='This stops and removes Kanade’s program and service. Your music stays where it is:'
    ['（「設定 → 音樂存放」列出的位置）']='(the places listed in “Settings → Music storage”)'
    ['確定要解除安裝嗎？']='Uninstall Kanade?'
    ['資料目錄 {1} 有資料庫（帳號、曲庫、雲端的授權）、備份、設定，和還沒匯入的下載與上傳。']='The data directory {1} has the database (accounts, library, cloud authorizations), backups, settings, and downloads and uploads that are not imported yet.'
    ['裡面還有這些，不會一起刪除：']='These are in there too and will not be deleted with it:'
    ['{1}（{2} 個檔案，{3}）']='{1} ({2} file(s), {3})'
    ['要刪除 Kanade 的資料嗎？確定刪除請輸入 DELETE']='Delete Kanade’s data? Type DELETE to delete it'
    ['上面列出的檔案還在。連它們也刪除的話，裡面的音樂無法復原。']='The files listed above are still there. If you delete them too, the music in them cannot be recovered.'
    ['要保留請直接按 Enter；確定連音樂一起刪除請輸入 DELETE MUSIC']='Press Enter to keep them; type DELETE MUSIC to delete the music as well'
    ['已解除安裝。']='Uninstalled.'
    ['資料保留在 {1}；重新安裝到同一個位置時會繼續使用。']='The data is kept in {1}; installing in the same place again will use it.'
    ['音樂和其他檔案保留在 {1}（要用 root 查看）。']='Music and other files are kept in {1} (only root can see them).'
    ['版本：{1}']='Version: {1}'
    ['位置：{1}（資料 {2}，{3}）']='Location: {1} (data {2}, {3})'
    ['公開網址：{1}']='Public address: {1}'
    ['監聽：{1}']='Listening on: {1}'
    ['服務管理：{1}']='Service manager: {1}'
    ['開機自動啟動：已關閉']='Start at boot: off'
    ['狀態：{1}']='Status: {1}'
    ['執行中']='running'
    ['執行中，但沒有回應']='running, but not answering'
    ['已停止']='stopped'
    ['沒有（BitTorrent 下載停用；可用 kanade-manager tools 安裝）']='none (BitTorrent downloads are off; install it with kanade-manager tools)'
    ['沒有（轉檔與 CUE 切割停用；可用 kanade-manager tools 安裝）']='none (converting and CUE splitting are off; install it with kanade-manager tools)'
    ['aria2：{1}']='aria2: {1}'
    ['FFmpeg：{1}']='FFmpeg: {1}'
    ['已在執行。']='It is already running.'
    ['已啟動：{1}/app/']='Started: {1}/app/'
    ['啟動後沒有回應，請查看記錄。']='It started, but does not answer. Please see the log.'
    ['已停止。']='Stopped.'
    ['已重新啟動。']='Restarted.'
    ['重新啟動後沒有回應，請查看記錄。']='It restarted, but does not answer. Please see the log.'
    ['這台機器沒有 systemd、OpenRC、SysV 或 cron，無法設定開機自動啟動；請用這台機器（或容器平台）的方式在開機時執行 kanade-manager start。']='This machine has no systemd, OpenRC, SysV or cron, so starting at boot cannot be set up here. Have the machine (or the container platform) run kanade-manager start at boot in its own way.'
    ['要關閉開機自動啟動嗎？']='Turn off starting at boot?'
    ['開機自動啟動：已關閉（{1}）']='Start at boot: off ({1})'
    ['要開啟開機自動啟動嗎？']='Turn on starting at boot?'
    ['已開啟開機自動啟動（{1}）。']='Kanade now starts at boot ({1}).'
    ['無法開啟開機自動啟動。']='Could not turn on starting at boot.'
    ['無法關閉開機自動啟動。']='Could not turn off starting at boot.'
    ['已關閉開機自動啟動。服務照常執行；機器重新開機後要自己啟動（kanade-manager start）。']='Kanade no longer starts at boot. The service keeps running; after the machine restarts, start it yourself (kanade-manager start).'
    ['用法：kanade-manager autostart [on|off]']='Usage: kanade-manager autostart [on|off]'
    ['還沒有記錄（{1}）。']='There is no log yet ({1}).'
    ['（持續查看：kanade-manager log -f）']='(to follow it: kanade-manager log -f)'
    ['要重設哪個帳號的密碼']='Reset the password of which account'
    ['隨機產生新密碼嗎？（選 n 自己輸入）']='Generate a random password? (choose n to type your own)'
    ['新密碼（至少 10 個字元）: ']='New password (at least 10 characters): '
    ['密碼至少要 10 個字元。']='The password needs at least 10 characters.'
    ['已重設 {1} 的密碼，所有登入都已登出。']='Reset the password of {1}; it is signed out everywhere.'
    ['新密碼：{1}']='New password: {1}'
    ['重設失敗（帳號 {1} 存在嗎？）。']='Could not reset it (is there an account {1}?).'
    ['備份失敗。']='The backup failed.'
    ['已備份：{1}']='Backed up: {1}'
    ['備份有帳號、曲庫與雲端的授權，不含音樂。音樂在：']='The backup has the accounts, the library and the cloud authorizations, not the music. The music is in:'
    ['伺服器也會每天備份一份到「設定 → 音樂存放」選的位置（預設是 Google Drive 的 Kanade/backups），保留 14 份。']='The server also makes a backup every day, in the place chosen in “Settings → Music storage” (Kanade/backups on Google Drive unless changed), and keeps 14.'
    ['{1} 裡沒有備份。Google Drive 的 Kanade/backups 裡有每天的備份：下載一份放進 {1} 再執行一次。']='There are no backups in {1}. Kanade/backups on Google Drive has a daily one: download one into {1} and run this again.'
    ['要用 Google Drive 上的備份（Kanade/backups，每天一份）：先下載放進 {1}。']='To use a backup from Google Drive (Kanade/backups, one a day), download it into {1} first.'
    ['更新失敗的版本留下的，舊版本不能用']='left by an update that failed; older versions cannot use it'
    ['還原前就無法讀取的']='could not be read when it was replaced'
    ['{1}) {2}（{3}）{4}']='{1}) {2} ({3}){4}'
    ['要還原哪一個']='Restore which one'
    ['沒有這個選項。']='There is no such choice.'
    ['{1} 不是 SQLite 資料庫，沒有還原。']='Not restored: {1} is not an SQLite database.'
    ['還原會以 {1} 取代目前的資料庫；之後的變更（新匯入、播放記錄等）都會消失。目前的資料庫會先另存一份。']='Restoring replaces the current database with {1}: everything changed since then (imports, listening history and so on) is gone. A copy of the current database is kept first.'
    ['確定還原嗎？']='Restore it?'
    ['讀不了目前的資料庫（損壞、不見了，或由較新的版本升級過），改為原樣保留它的檔案。']='The current database cannot be read (damaged, missing, or upgraded by a newer version), so its files are kept as they are.'
    ['無法停止服務，沒有還原。']='Not restored: could not stop the service.'
    ['無法複製備份或保留目前的資料庫（磁碟空間不足？），沒有還原。']='Not restored: could not copy the backup or keep the current database (is the disk full?).'
    ['無法複製備份（磁碟空間不足？），沒有還原。']='Not restored: could not copy the backup (is the disk full?).'
    ['無法替換資料庫，沒有還原；服務已用原本的資料庫重新啟動。']='Not restored: could not replace the database. The service was started again with the one it had.'
    ['已還原並重新啟動。']='Restored and restarted.'
    ['已還原，但服務沒有回應，請用 kanade-manager log 查看記錄。']='Restored, but the service does not answer; see its log with kanade-manager log.'
    ['原本的資料庫存為 {1}。']='The database from before is kept as {1}.'
    ['（無）']='(none)'
    ['信任的代理：{1}']='Trusted proxy: {1}'
    ['1) 修改公開網址']='1) Change the public address'
    ['2) 修改監聽位址']='2) Change the listening address'
    ['3) 修改信任的代理']='3) Change the trusted proxy'
    ['0) 返回']='0) Back'
    ['新的公開網址（例如 https://music.example.com）']='New public address (such as https://music.example.com)'
    ['新的監聽位址（只給本機用 127.0.0.1:8080；對外 0.0.0.0:8080）']='New listening address (127.0.0.1:8080 for this machine only; 0.0.0.0:8080 for others too)'
    ['已修改。']='Changed.'
    ['已連線 Google Drive 的話：重新導向 URI 可能也變了，重新啟動後到「設定 → 更換用戶端」查看，加到 Google Cloud 的 OAuth 用戶端。']='If Google Drive is connected: the redirect URI may have changed too. After the restart, see “Settings → Change client” and add it to the OAuth client in Google Cloud.'
    ['現在重新啟動套用嗎？']='Restart now to apply it?'
    ['aria2 和 FFmpeg 都有了：{1}、{2}']='aria2 and FFmpeg are both here: {1}, {2}'
    ['重新啟動後才會用到：播放中的歌會中斷；下載中的任務會在重新啟動後繼續，做種中的任務會結束。']='They are used after a restart: songs that are playing stop, downloads go on after it, and seeding ends.'
    ['現在重新啟動嗎？']='Restart now?'
    ['下次啟動時會用到。']='They will be used the next time Kanade starts.'
    ['語言只能是 zh-Hant、zh-Hans、en 或 ja。']='The language must be zh-Hant, zh-Hans, en or ja.'
    ['還沒有安裝 Kanade：這次先用這個語言，從選單安裝時會記住。']='Kanade is not installed yet: this language is used for now, and kept when you install from the menu.'
    ['之後都用這個語言。']='This language is used from now on.'
    ['已安裝的版本：要用 sudo 才看得到（sudo kanade-manager version）']='Installed version: only root can see it (sudo kanade-manager version)'
    ['已安裝：{1}（{2}）']='Installed: {1} ({2})'
    ['尚未安裝']='Not installed'
    ['（查詢失敗）']='(could not be found out)'
    ['最新版本：{1}']='Latest version: {1}'
    ['Kanade 管理腳本']='Kanade management script'
    ['用法：kanade-manager [指令]   （不帶指令時顯示選單）']='Usage: kanade-manager [command]   (without one, shows a menu)'
    ['安裝']='Install'
    ['更新到最新版本（kanade-manager 一併更新）']='Update to the latest version (kanade-manager with it)'
    ['解除安裝']='Uninstall'
    ['狀態']='Status'
    ['啟動']='Start'
    ['停止']='Stop'
    ['重新啟動']='Restart'
    ['查看記錄']='Show the log'
    ['開機自動啟動（不帶參數時顯示目前設定並詢問）']='Start at boot (without an argument, shows how it is and asks)'
    ['重設密碼']='Reset a password'
    ['修改網址與監聽位址']='Change the addresses'
    ['備份資料庫']='Back up the database'
    ['還原資料庫']='Restore the database'
    ['安裝 aria2 與 FFmpeg']='Install aria2 and FFmpeg'
    ['這個工具的語言']='The language of this tool'
    ['版本']='Version'
    ['說明']='This help'
    ['只有這一次用這個語言']='Use this language just this once'
    ['專案：{1}']='Project: {1}'
    ['Kanade 管理選單']='Kanade menu'
    ['已安裝 {1}']='{1} installed'
    ['更新']='Update'
    ['開機自動啟動']='Start at boot'
    ['離開']='Quit'
  )
}

texts_ja() {
  T=(
    ['無法建立暫存目錄。']='一時ディレクトリを作成できません。'
    ['這個腳本只支援 Linux。']='このスクリプトは Linux 専用です。'
    ['請用 root 執行（例如：sudo kanade-manager {1}）。']='root で実行してください（例：sudo kanade-manager {1}）。'
    ['目前只提供 amd64 和 arm64 的版本，這台機器是 {1}。可以從原始碼編譯：https://github.com/{2}']='配布しているのは amd64 版と arm64 版だけです。このマシンは {1} です。ソースからビルドできます：https://github.com/{2}'
    ['KANADE_INIT 只能是 systemd、openrc、sysv 或 none。']='KANADE_INIT に指定できるのは systemd、openrc、sysv、none だけです。'
    ['缺少：{1}。請先安裝後再執行。']='次のコマンドがありません：{1}。インストールしてからもう一度実行してください。'
    ['下載 aria2 靜態版（約 6 MB）……']='aria2 の静的ビルドをダウンロードしています（約 6 MB）…'
    ['下載 aria2 失敗。']='aria2 をダウンロードできませんでした。'
    ['aria2 校驗失敗（SHA-256 不符），沒有安裝。請重試，或換一個代理。']='aria2 の SHA-256 が一致しないため、インストールしませんでした。もう一度試すか、別のプロキシを使ってください。'
    ['無法解開 aria2 的 zip 檔：需要 unzip、bsdtar 或 python3 其中之一。']='aria2 の zip を展開できません。unzip、bsdtar、python3 のいずれかが必要です。'
    ['下載的 aria2 無法在這台機器執行。']='ダウンロードした aria2 はこのマシンで動きません。'
    ['已安裝 aria2：{1}/tools/aria2/aria2c']='aria2 をインストールしました：{1}/tools/aria2/aria2c'
    ['{1} 所在的磁碟剩不到 600 MB，沒有下載 FFmpeg。']='{1} のあるディスクの空きが 600 MB 未満のため、FFmpeg をダウンロードしませんでした。'
    ['下載 FFmpeg {1} 靜態版（約 150 MB）……']='FFmpeg {1} の静的ビルドをダウンロードしています（約 150 MB）…'
    ['下載 FFmpeg 失敗。']='FFmpeg をダウンロードできませんでした。'
    ['FFmpeg 校驗失敗（SHA-256 不符），沒有安裝。請重試，或換一個代理。']='FFmpeg の SHA-256 が一致しないため、インストールしませんでした。もう一度試すか、別のプロキシを使ってください。'
    ['解壓縮 FFmpeg……']='FFmpeg を展開しています…'
    ['無法解壓縮 FFmpeg：需要 xz 或 python3。']='FFmpeg を展開できません。xz か python3 が必要です。'
    ['下載的 FFmpeg 無法在這台機器執行（需要 glibc 2.28 以上）。']='ダウンロードした FFmpeg はこのマシンで動きません（glibc 2.28 以降が必要です）。'
    ['已安裝 FFmpeg：{1}/tools/ffmpeg/bin/ffmpeg']='FFmpeg をインストールしました：{1}/tools/ffmpeg/bin/ffmpeg'
    ['Kanade 用 aria2 下載 BitTorrent，用 FFmpeg 轉檔與切割 CUE 整軌；沒有也能執行，只是少了這些功能。']='Kanade は BitTorrent のダウンロードに aria2 を、変換と CUE イメージの分割に FFmpeg を使います。なくても動きますが、その機能は使えません。'
    ['要用系統的套件管理員安裝{1} 嗎？']='システムのパッケージマネージャーで{1} をインストールしますか？'
    ['套件管理員裝不了 {1}。']='パッケージマネージャーでは {1} をインストールできませんでした。'
    ['可以改用 GitHub 上的靜態版（Kanade 開發時用的同一版），裝在 {1}/tools，解除安裝時一併移除。']='代わりに GitHub の静的ビルド（Kanade の開発で使っているもの）を使えます。{1}/tools に置き、アンインストール時に一緒に削除します。'
    ['FFmpeg 要下載約 150 MB，裝好後佔約 330 MB。']='FFmpeg のダウンロードは約 150 MB、インストール後は約 330 MB です。'
    ['要下載{1} 的靜態版嗎？']='{1} の静的ビルドをダウンロードしますか？'
    ['沒有 aria2c：BitTorrent 下載會停用。之後可以用 kanade-manager tools 安裝。']='aria2c がないため、BitTorrent のダウンロードは無効です。あとから kanade-manager tools でインストールできます。'
    ['沒有 FFmpeg：APE、WAV、整軌 CUE 等檔案會等到裝了 FFmpeg 再處理。之後可以用 kanade-manager tools 安裝。']='FFmpeg がないため、APE、WAV、CUE イメージなどはインストールされるまで処理を待ちます。あとから kanade-manager tools でインストールできます。'
    ['還沒有安裝 Kanade（找不到 {1}）。']='Kanade はまだインストールされていません（{1} がありません）。'
    ['前面是哪一種代理？']='手前にあるプロキシはどれですか？'
    ['Kanade 用它分辨登入來自哪裡：選錯時，別人可以假冒來源不斷猜密碼；不選時，所有人算同一個來源，']='Kanade はこれでログイン元を見分けます。間違えると、送信元を偽ってパスワードを試し続けられます。選ばない場合は全員が同じ送信元とみなされ、'
    ['一個人猜錯幾次密碼就會讓所有人 15 分鐘內無法用密碼登入。']='だれか一人が何度かパスワードを間違えると、全員が 15 分間パスワードでログインできなくなります。'
    ['1) Cloudflare：Cloudflare Tunnel，或經 Cloudflare 代理（橘色雲朵）到這台的 Nginx、Caddy']='1) Cloudflare：Cloudflare Tunnel、または Cloudflare のプロキシ（オレンジの雲）からこのマシンの Nginx や Caddy へ'
    ['2) 這台機器上的 Nginx、Caddy 等（前面沒有 Cloudflare）']='2) このマシンの Nginx や Caddy など（手前に Cloudflare なし）'
    ['3) 其他或不確定（之後可用 kanade-manager config 設定）']='3) その他、またはわからない（あとから kanade-manager config で設定できます）'
    ['請選擇']='選択'
    ['下載失敗，{1} 秒後重試……']='ダウンロードに失敗しました。{1} 秒後にもう一度試します…'
    ['在中國大陸連 GitHub 較慢時，可以用代理（https 開頭、/ 結尾，例如 https://ghproxy.net/）。']='中国本土など GitHub への接続が遅い場合は、プロキシを使えます（https で始まり / で終わるもの。例：https://ghproxy.net/）。'
    ['GitHub 代理（不用就直接按 Enter）']='GitHub のプロキシ（使わない場合はそのまま Enter）'
    ['代理位址要以 https:// 開頭。']='プロキシのアドレスは https:// で始めてください。'
    ['下載 {1} ……']='{1} をダウンロードしています…'
    ['下載失敗：{1}']='ダウンロードできませんでした：{1}'
    ['下載校驗檔失敗。']='チェックサムのファイルをダウンロードできませんでした。'
    ['檔案校驗失敗（SHA-256 不符），已停止。請重試，或換一個代理。']='ファイルの SHA-256 が一致しないため、中止しました。もう一度試すか、別のプロキシを使ってください。'
    ['解壓縮失敗。']='展開できませんでした。'
    ['壓縮檔裡沒有 kanade。']='アーカイブの中に kanade がありません。'
    ['下載的程式無法在這台機器執行。']='ダウンロードしたプログラムはこのマシンで動きません。'
    ['下載的管理腳本沒有通過檢查，kanade-manager 沒有更新。']='ダウンロードした管理スクリプトが検査を通らなかったため、kanade-manager は更新していません。'
    ['這個腳本不完整，kanade-manager 沒有更新。']='このスクリプトは不完全なため、kanade-manager は更新していません。'
    ['沒有安裝 kanade-manager：請把這個腳本存成檔案再執行（curl … -o kanade.sh && sudo bash kanade.sh）。']='kanade-manager はインストールしていません。このスクリプトをファイルに保存してから実行してください（curl … -o kanade.sh && sudo bash kanade.sh）。'
    ['這台機器沒有 systemd、OpenRC 或 SysV。要加一個 @reboot 排程，開機時自動啟動嗎？']='このマシンには systemd、OpenRC、SysV がありません。起動時に自動で始まるように @reboot の cron を追加しますか？'
    ['SysV（{1}/{2}）']='SysV（{1}/{2}）'
    ['60 秒內沒有停止，強制結束。']='60 秒以内に停止しなかったため、強制終了します。'
    ['還在啟動（可能正在升級資料庫），繼續等…']='まだ起動中です（データベースを更新している可能性があります）。待っています…'
    ['Kanade 已安裝在 {1}（{2}）。要更新請選「更新」。']='Kanade はすでに {1} にインストールされています（{2}）。更新するには「更新」を選んでください。'
    ['安裝 Kanade']='Kanade をインストール'
    ['程式與資料：{1}（資料在 {2}）']='プログラムとデータ：{1}（データは {2}）'
    ['服務管理：{1}；以系統帳號 {2} 執行']='サービス管理：{1}（システムアカウント {2} で実行）'
    ['安裝位置']='インストール先'
    ['安裝位置要用絕對路徑。']='インストール先は絶対パスで指定してください。'
    ['安裝位置不能有引號、反斜線、$、%、` 或控制字元（空白、括號和中文都可以）。']='インストール先に引用符、バックスラッシュ、$、%、`、制御文字は使えません（空白、括弧、日本語は使えます）。'
    ['Kanade 怎麼被連到？']='Kanade にはどうやって接続しますか？'
    ['1) 透過網域：Cloudflare Tunnel、Nginx、Caddy 等反向代理（建議）']='1) ドメイン経由：Cloudflare Tunnel、Nginx、Caddy などのリバースプロキシ（推奨）'
    ['只在本機監聽，由代理提供 https。passkey 需要 https 網域。']='このマシンの中だけで待ち受け、https はプロキシが提供します。パスキーには https のドメインが必要です。'
    ['2) 直接用 IP 和連接埠']='2) IP アドレスとポートで直接'
    ['連 Google Drive 時要多一步（授權後把瀏覽器的網址貼回）；密碼以未加密的 http 傳送，也不能用 passkey。']='Google Drive の接続に一手間増えます（認証後にブラウザーのアドレスを貼り付ける）。パスワードは暗号化されない http で送られ、パスキーも使えません。'
    ['連接埠']='ポート'
    ['連接埠要是數字。']='ポートは数字で指定してください。'
    ['公開網址（例如 https://music.example.com）']='公開 URL（例：https://music.example.com）'
    ['請用 KANADE_PUBLIC_URL 指定公開網址。']='KANADE_PUBLIC_URL で公開 URL を指定してください。'
    ['連接埠 {1} 已被其他程式使用，請換一個。']='ポート {1} はほかのプログラムが使っています。別のポートを選んでください。'
    ['管理員帳號']='管理者のユーザー名'
    ['下載的管理腳本沒有通過檢查，kanade-manager 不更新。']='ダウンロードした管理スクリプトが検査を通らなかったため、kanade-manager は更新しません。'
    ['無法建立系統帳號 {1}。']='システムアカウント {1} を作成できません。'
    ['無法建立 {1}。']='{1} を作成できません。'
    ['無法寫入 {1}（磁碟空間不足？）。']='{1} に書き込めません（ディスクの空き不足？）。'
    ['無法設定 {1} 的權限。']='{1} の権限を設定できません。'
    ['設定監聽位址失敗。']='待ち受けアドレスを設定できませんでした。'
    ['設定公開網址失敗。']='公開 URL を設定できませんでした。'
    ['設定代理失敗。']='プロキシを設定できませんでした。'
    ['找到原有的資料（{1}），沿用其中的曲庫與帳號。']='既存のデータ（{1}）が見つかりました。ライブラリとアカウントを引き継ぎます。'
    ['建立管理員失敗：{1}']='管理者を作成できませんでした：{1}'
    ['無法寫入 {1}。']='{1} に書き込めません。'
    ['無法建立服務。']='サービスを作成できません。'
    ['啟動服務……']='サービスを起動しています…'
    ['Kanade {1} 安裝完成，已在執行。']='Kanade {1} をインストールし、起動しました。'
    ['Kanade 已安裝，但 30 秒內沒有回應；請用 kanade-manager log 查看記錄。']='Kanade をインストールしましたが、30 秒以内に応答がありません。kanade-manager log でログを確認してください。'
    ['網址：{1}/app/']='URL：{1}/app/'
    ['本機：{1}/app/（請把網域的反向代理指到這裡）']='このマシン：{1}/app/（ドメインのリバースプロキシをここに向けてください）'
    ['帳號：{1}']='ユーザー名：{1}'
    ['密碼：{1}']='パスワード：{1}'
    ['帳號：沿用原有的帳號（忘了密碼可以用 kanade-manager password 重設）']='アカウント：以前のものを引き継ぎます（パスワードを忘れた場合は kanade-manager password で再設定できます）'
    ['資料：{1}']='データ：{1}'
    ['開機自動啟動：已開啟（{1}）']='自動起動：オン（{1}）'
    ['開機自動啟動：沒有設定（可用 kanade-manager autostart 開啟）']='自動起動：未設定（kanade-manager autostart でオンにできます）'
    ['下一步：']='次の手順：'
    ['1. 用上面的帳號登入，到「設定 → 音樂存放」選擇音樂要放在哪裡：Google Drive、OneDrive、R2／S3，']='1. 上のアカウントでログインし、「設定 → 音楽の保存」で音楽の保存先を選びます：Google Drive、OneDrive、R2／S3、'
    ['或這台伺服器上的資料夾。']='またはこのサーバーのフォルダー。'
    ['用 IP 連線 Google Drive 時，授權後瀏覽器會停在打不開的 localhost 頁面，把那個網址貼回 Kanade 就完成了。']='IP アドレスで Google Drive を接続すると、認証後にブラウザーが開けない localhost のページで止まります。そのアドレスを Kanade に貼り付ければ完了です。'
    ['2. 設好 https 網域（kanade-manager config 修改公開網址）後，可以在「設定 → 帳號」改用 passkey。']='2. https のドメインを用意したら（公開 URL は kanade-manager config で変更）、「設定 → アカウント」でパスキーに切り替えられます。'
    ['2. 登入後可以在「設定 → 帳號」改用 passkey。']='2. ログイン後、「設定 → アカウント」でパスキーに切り替えられます。'
    ['這組密碼只顯示這一次；忘了可以用 kanade-manager password 重設。']='このパスワードが表示されるのは今回だけです。忘れたら kanade-manager password で再設定できます。'
    ['之後輸入 kanade-manager 開啟管理選單。']='今後は kanade-manager で管理メニューを開けます。'
    ['防火牆或雲端安全群組要開放連接埠 {1}。']='ファイアウォールやクラウドのセキュリティグループでポート {1} を開けてください。'
    ['無法下載管理腳本，kanade-manager 沒有更新。']='管理スクリプトをダウンロードできないため、kanade-manager は更新していません。'
    ['kanade-manager 已是這個版本的腳本。']='kanade-manager はすでにこのバージョンのスクリプトです。'
    ['已更新 kanade-manager（Kanade 沒有變動，服務沒有重新啟動）。']='kanade-manager を更新しました（Kanade 本体に変更はなく、サービスも再起動していません）。'
    ['沒有設定前面的代理：所有登入都算同一個來源，一個人猜錯幾次密碼就會擋住所有人。請執行 kanade-manager config 選「修改信任的代理」。']='手前のプロキシが設定されていません。すべてのログインが同じ送信元とみなされ、一人が何度かパスワードを間違えると全員が締め出されます。kanade-manager config で「信頼するプロキシを変更」を選んでください。'
    ['查不到最新版本，請檢查網路或換一個代理。']='最新バージョンを確認できません。ネットワークを確認するか、別のプロキシを使ってください。'
    ['目前版本：{1}；可用版本：{2}']='現在のバージョン：{1}、利用できるバージョン：{2}'
    ['已是這個版本，仍要重新安裝嗎？']='すでにこのバージョンです。もう一度インストールしますか？'
    ['更新會重新啟動服務：播放中的歌會中斷；下載中的任務會在重新啟動後繼續，做種中的任務會結束。']='更新するとサービスが再起動します。再生中の曲は止まり、ダウンロードは再起動後に再開し、シードは終了します。'
    ['繼續更新嗎？']='更新を続けますか？'
    ['下載到的程式是 {1}，不是 {2}，沒有更新。剛發佈新版時 GitHub 可能還在提供舊的檔案，請過幾分鐘再試。']='ダウンロードしたプログラムは {2} ではなく {1} だったため、更新していません。公開直後は GitHub が古いファイルを返すことがあります。数分後にもう一度試してください。'
    ['無法寫入 {1}.new（磁碟空間不足？），沒有更新。']='{1}.new に書き込めないため（ディスクの空き不足？）、更新していません。'
    ['無法建立 {1}/backups，沒有更新。']='{1}/backups を作成できないため、更新していません。'
    ['無法停止服務，沒有更新。']='サービスを停止できないため、更新していません。'
    ['更新前備份資料庫失敗，沒有更新；服務已用 {1} 重新啟動。']='更新前のデータベースのバックアップに失敗したため、更新していません。サービスは {1} で再起動しました。'
    ['已備份資料庫：{1}']='データベースをバックアップしました：{1}'
    ['無法替換程式（磁碟空間不足？），沒有更新；服務已用 {1} 重新啟動。']='プログラムを置き換えられないため（ディスクの空き不足？）、更新していません。サービスは {1} で再起動しました。'
    ['已更新到 {1}。']='{1} に更新しました。'
    ['無法下載這個版本的管理腳本，kanade-manager 沒有更新；之後可再執行 kanade-manager update。']='このバージョンの管理スクリプトをダウンロードできないため、kanade-manager は更新していません。あとで kanade-manager update をもう一度実行してください。'
    ['kanade-manager 仍是原本的版本；之後可再執行 kanade-manager update。']='kanade-manager は元のバージョンのままです。あとで kanade-manager update をもう一度実行してください。'
    ['新版本沒有正常啟動，退回 {1}。']='新しいバージョンが正常に起動しなかったため、{1} に戻します。'
    ['無法停止服務，沒有退回：{1} 仍是 {2}，舊的程式在 {1}.old。請先執行 kanade-manager stop，再執行 mv -f {1}.old {1}；新版本若已升級資料庫，再執行 kanade-manager restore 選 {3}，最後啟動。']='サービスを停止できないため、元に戻していません。{1} は {2} のままで、古いプログラムは {1}.old にあります。kanade-manager stop を実行してから mv -f {1}.old {1} を実行してください。新しいバージョンがデータベースを更新していた場合は、kanade-manager restore で {3} を選び、最後に起動してください。'
    ['新版本已把資料庫升級（schema {1} → {2}），{3} 無法使用它，但換回更新前的備份失敗（磁碟空間不足？），所以沒有退回：{4} 仍是 {5}，舊的程式在 {4}.old。請在服務停止時執行 mv -f {4}.old {4}，再執行 kanade-manager restore 選 {6}。']='新しいバージョンがデータベースを更新しており（schema {1} → {2}）、{3} では使えません。更新前のバックアップに戻すこともできなかったため（ディスクの空き不足？）、元に戻していません。{4} は {5} のままで、古いプログラムは {4}.old にあります。サービスを停止した状態で mv -f {4}.old {4} を実行し、kanade-manager restore で {6} を選んでください。'
    ['無法放回舊的程式（{1}.old），請手動處理。資料庫更新前的備份在 {2}。']='古いプログラム（{1}.old）を戻せませんでした。手動で戻してください。更新前のデータベースのバックアップは {2} です。'
    ['新版本已把資料庫升級（schema {1} → {2}），{3} 無法使用它：已換回更新前的備份。新版本留下的資料庫另存為 {4}。']='新しいバージョンがデータベースを更新しており（schema {1} → {2}）、{3} では使えないため、更新前のバックアップに戻しました。新しいバージョンのデータベースは {4} に保存しています。'
    ['無法確認新版本有沒有升級資料庫。若 {1} 啟動後顯示資料庫的錯誤，請執行 kanade-manager restore 選 {2}。']='新しいバージョンがデータベースを更新したかどうか確認できません。{1} の起動後にデータベースのエラーが出る場合は、kanade-manager restore で {2} を選んでください。'
    ['已退回 {1} 並重新啟動。資料庫更新前的備份在 {2}。']='{1} に戻して再起動しました。更新前のデータベースのバックアップは {2} です。'
    ['放回 {1} 後，無法確認服務正以它運行，請用 kanade-manager log 查看記錄。資料庫更新前的備份在 {2}。']='{1} に戻しましたが、サービスがそのバージョンで動いているか確認できません。kanade-manager log でログを確認してください。更新前のデータベースのバックアップは {2} です。'
    ['（曲庫還沒有歌曲）']='（ライブラリにはまだ曲がありません）'
    ['{1}（{2}）']='{1}（{2}）'
    ['{1}，只讀來源']='{1}、読み取り専用ソース'
    ['{1}：{2} 首']='{1}：{2} 曲'
    ['這會停止並移除 Kanade 的程式與服務。音樂會留在原處：']='Kanade のプログラムとサービスを停止して削除します。音楽は元の場所に残ります：'
    ['（「設定 → 音樂存放」列出的位置）']='（「設定 → 音楽の保存」に表示される場所）'
    ['確定要解除安裝嗎？']='アンインストールしますか？'
    ['資料目錄 {1} 有資料庫（帳號、曲庫、雲端的授權）、備份、設定，和還沒匯入的下載與上傳。']='データディレクトリ {1} には、データベース（アカウント、ライブラリ、クラウドの認証）、バックアップ、設定と、まだ取り込んでいないダウンロードやアップロードがあります。'
    ['裡面還有這些，不會一起刪除：']='次のものも中にありますが、一緒には削除しません：'
    ['{1}（{2} 個檔案，{3}）']='{1}（{2} 個のファイル、{3}）'
    ['要刪除 Kanade 的資料嗎？確定刪除請輸入 DELETE']='Kanade のデータを削除しますか？削除するには DELETE と入力してください'
    ['上面列出的檔案還在。連它們也刪除的話，裡面的音樂無法復原。']='上に表示したファイルはまだ残っています。これも削除すると、中の音楽は元に戻せません。'
    ['要保留請直接按 Enter；確定連音樂一起刪除請輸入 DELETE MUSIC']='残す場合はそのまま Enter。音楽も一緒に削除するには DELETE MUSIC と入力してください'
    ['已解除安裝。']='アンインストールしました。'
    ['資料保留在 {1}；重新安裝到同一個位置時會繼續使用。']='データは {1} に残っています。同じ場所にもう一度インストールすると引き継がれます。'
    ['音樂和其他檔案保留在 {1}（要用 root 查看）。']='音楽やその他のファイルは {1} に残っています（見るには root が必要です）。'
    ['版本：{1}']='バージョン：{1}'
    ['位置：{1}（資料 {2}，{3}）']='場所：{1}（データ {2}、{3}）'
    ['公開網址：{1}']='公開 URL：{1}'
    ['監聽：{1}']='待ち受け：{1}'
    ['服務管理：{1}']='サービス管理：{1}'
    ['開機自動啟動：已關閉']='自動起動：オフ'
    ['狀態：{1}']='状態：{1}'
    ['執行中']='実行中'
    ['執行中，但沒有回應']='実行中ですが、応答がありません'
    ['已停止']='停止中'
    ['沒有（BitTorrent 下載停用；可用 kanade-manager tools 安裝）']='なし（BitTorrent のダウンロードは無効。kanade-manager tools でインストールできます）'
    ['沒有（轉檔與 CUE 切割停用；可用 kanade-manager tools 安裝）']='なし（変換と CUE の分割は無効。kanade-manager tools でインストールできます）'
    ['aria2：{1}']='aria2：{1}'
    ['FFmpeg：{1}']='FFmpeg：{1}'
    ['已在執行。']='すでに実行中です。'
    ['已啟動：{1}/app/']='起動しました：{1}/app/'
    ['啟動後沒有回應，請查看記錄。']='起動しましたが、応答がありません。ログを確認してください。'
    ['已停止。']='停止しました。'
    ['已重新啟動。']='再起動しました。'
    ['重新啟動後沒有回應，請查看記錄。']='再起動しましたが、応答がありません。ログを確認してください。'
    ['這台機器沒有 systemd、OpenRC、SysV 或 cron，無法設定開機自動啟動；請用這台機器（或容器平台）的方式在開機時執行 kanade-manager start。']='このマシンには systemd、OpenRC、SysV、cron がないため、自動起動を設定できません。このマシン（またはコンテナー環境）の方法で、起動時に kanade-manager start を実行してください。'
    ['要關閉開機自動啟動嗎？']='自動起動をオフにしますか？'
    ['開機自動啟動：已關閉（{1}）']='自動起動：オフ（{1}）'
    ['要開啟開機自動啟動嗎？']='自動起動をオンにしますか？'
    ['已開啟開機自動啟動（{1}）。']='自動起動をオンにしました（{1}）。'
    ['無法開啟開機自動啟動。']='自動起動をオンにできません。'
    ['無法關閉開機自動啟動。']='自動起動をオフにできません。'
    ['已關閉開機自動啟動。服務照常執行；機器重新開機後要自己啟動（kanade-manager start）。']='自動起動をオフにしました。サービスはこのまま動き続けます。マシンを再起動したあとは自分で起動してください（kanade-manager start）。'
    ['用法：kanade-manager autostart [on|off]']='使い方：kanade-manager autostart [on|off]'
    ['還沒有記錄（{1}）。']='まだログがありません（{1}）。'
    ['（持續查看：kanade-manager log -f）']='（続けて表示：kanade-manager log -f）'
    ['要重設哪個帳號的密碼']='パスワードを再設定するアカウント'
    ['隨機產生新密碼嗎？（選 n 自己輸入）']='新しいパスワードを自動で作りますか？（自分で入力する場合は n）'
    ['新密碼（至少 10 個字元）: ']='新しいパスワード（10 文字以上）: '
    ['密碼至少要 10 個字元。']='パスワードは 10 文字以上にしてください。'
    ['已重設 {1} 的密碼，所有登入都已登出。']='{1} のパスワードを再設定し、すべての端末からログアウトしました。'
    ['新密碼：{1}']='新しいパスワード：{1}'
    ['重設失敗（帳號 {1} 存在嗎？）。']='再設定できませんでした（アカウント {1} はありますか？）。'
    ['備份失敗。']='バックアップに失敗しました。'
    ['已備份：{1}']='バックアップしました：{1}'
    ['備份有帳號、曲庫與雲端的授權，不含音樂。音樂在：']='バックアップに含まれるのはアカウント、ライブラリ、クラウドの認証で、音楽は含まれません。音楽の場所：'
    ['伺服器也會每天備份一份到「設定 → 音樂存放」選的位置（預設是 Google Drive 的 Kanade/backups），保留 14 份。']='サーバーも毎日、「設定 → 音楽の保存」で選んだ場所（初期設定は Google Drive の Kanade/backups）にバックアップし、14 個まで残します。'
    ['{1} 裡沒有備份。Google Drive 的 Kanade/backups 裡有每天的備份：下載一份放進 {1} 再執行一次。']='{1} にバックアップがありません。Google Drive の Kanade/backups に毎日のバックアップがあります。ひとつダウンロードして {1} に入れ、もう一度実行してください。'
    ['要用 Google Drive 上的備份（Kanade/backups，每天一份）：先下載放進 {1}。']='Google Drive のバックアップ（Kanade/backups、1 日 1 個）を使う場合は、先にダウンロードして {1} に入れてください。'
    ['更新失敗的版本留下的，舊版本不能用']='失敗した更新のもので、古いバージョンでは使えません'
    ['還原前就無法讀取的']='復元前から読み取れなかったもの'
    ['{1}) {2}（{3}）{4}']='{1}) {2}（{3}）{4}'
    ['要還原哪一個']='復元するもの'
    ['沒有這個選項。']='その選択肢はありません。'
    ['{1} 不是 SQLite 資料庫，沒有還原。']='{1} は SQLite のデータベースではないため、復元していません。'
    ['還原會以 {1} 取代目前的資料庫；之後的變更（新匯入、播放記錄等）都會消失。目前的資料庫會先另存一份。']='復元すると、現在のデータベースが {1} に置き換わり、それ以降の変更（取り込みや再生履歴など）は失われます。現在のデータベースは先に別名で保存します。'
    ['確定還原嗎？']='復元しますか？'
    ['讀不了目前的資料庫（損壞、不見了，或由較新的版本升級過），改為原樣保留它的檔案。']='現在のデータベースを読み取れないため（破損、消失、または新しいバージョンによる更新）、ファイルをそのまま保存します。'
    ['無法停止服務，沒有還原。']='サービスを停止できないため、復元していません。'
    ['無法複製備份或保留目前的資料庫（磁碟空間不足？），沒有還原。']='バックアップのコピーか現在のデータベースの保存ができないため（ディスクの空き不足？）、復元していません。'
    ['無法複製備份（磁碟空間不足？），沒有還原。']='バックアップをコピーできないため（ディスクの空き不足？）、復元していません。'
    ['無法替換資料庫，沒有還原；服務已用原本的資料庫重新啟動。']='データベースを置き換えられないため、復元していません。サービスは元のデータベースで再起動しました。'
    ['已還原並重新啟動。']='復元して再起動しました。'
    ['已還原，但服務沒有回應，請用 kanade-manager log 查看記錄。']='復元しましたが、サービスが応答しません。kanade-manager log でログを確認してください。'
    ['原本的資料庫存為 {1}。']='元のデータベースは {1} に保存しています。'
    ['（無）']='（なし）'
    ['信任的代理：{1}']='信頼するプロキシ：{1}'
    ['1) 修改公開網址']='1) 公開 URL を変更'
    ['2) 修改監聽位址']='2) 待ち受けアドレスを変更'
    ['3) 修改信任的代理']='3) 信頼するプロキシを変更'
    ['0) 返回']='0) 戻る'
    ['新的公開網址（例如 https://music.example.com）']='新しい公開 URL（例：https://music.example.com）'
    ['新的監聽位址（只給本機用 127.0.0.1:8080；對外 0.0.0.0:8080）']='新しい待ち受けアドレス（このマシンだけなら 127.0.0.1:8080、外部からも接続するなら 0.0.0.0:8080）'
    ['已修改。']='変更しました。'
    ['已連線 Google Drive 的話：重新導向 URI 可能也變了，重新啟動後到「設定 → 更換用戶端」查看，加到 Google Cloud 的 OAuth 用戶端。']='Google Drive を接続している場合、リダイレクト URI も変わった可能性があります。再起動後に「設定 → クライアントを変更」で確認し、Google Cloud の OAuth クライアントに追加してください。'
    ['現在重新啟動套用嗎？']='今すぐ再起動して適用しますか？'
    ['aria2 和 FFmpeg 都有了：{1}、{2}']='aria2 と FFmpeg はどちらもあります：{1}、{2}'
    ['重新啟動後才會用到：播放中的歌會中斷；下載中的任務會在重新啟動後繼續，做種中的任務會結束。']='使われるのは再起動後です。再生中の曲は止まり、ダウンロードは再起動後に再開し、シードは終了します。'
    ['現在重新啟動嗎？']='今すぐ再起動しますか？'
    ['下次啟動時會用到。']='次回の起動時から使われます。'
    ['語言只能是 zh-Hant、zh-Hans、en 或 ja。']='言語に指定できるのは zh-Hant、zh-Hans、en、ja だけです。'
    ['還沒有安裝 Kanade：這次先用這個語言，從選單安裝時會記住。']='Kanade はまだインストールされていません。今回はこの言語を使い、メニューからインストールすると記憶します。'
    ['之後都用這個語言。']='今後はこの言語を使います。'
    ['已安裝的版本：要用 sudo 才看得到（sudo kanade-manager version）']='インストール済みのバージョン：表示するには sudo が必要です（sudo kanade-manager version）'
    ['已安裝：{1}（{2}）']='インストール済み：{1}（{2}）'
    ['尚未安裝']='未インストール'
    ['（查詢失敗）']='（確認できませんでした）'
    ['最新版本：{1}']='最新バージョン：{1}'
    ['Kanade 管理腳本']='Kanade 管理スクリプト'
    ['用法：kanade-manager [指令]   （不帶指令時顯示選單）']='使い方：kanade-manager [コマンド]   （省略するとメニューを表示）'
    ['安裝']='インストール'
    ['更新到最新版本（kanade-manager 一併更新）']='最新バージョンに更新（kanade-manager も一緒に）'
    ['解除安裝']='アンインストール'
    ['狀態']='状態'
    ['啟動']='起動'
    ['停止']='停止'
    ['重新啟動']='再起動'
    ['查看記錄']='ログを表示'
    ['開機自動啟動（不帶參數時顯示目前設定並詢問）']='自動起動（引数を省略すると現在の設定を表示して確認）'
    ['重設密碼']='パスワードを再設定'
    ['修改網址與監聽位址']='URL と待ち受けアドレスを変更'
    ['備份資料庫']='データベースをバックアップ'
    ['還原資料庫']='データベースを復元'
    ['安裝 aria2 與 FFmpeg']='aria2 と FFmpeg をインストール'
    ['這個工具的語言']='このツールの言語'
    ['版本']='バージョン'
    ['說明']='このヘルプ'
    ['只有這一次用這個語言']='今回だけこの言語を使う'
    ['專案：{1}']='プロジェクト：{1}'
    ['Kanade 管理選單']='Kanade 管理メニュー'
    ['已安裝 {1}']='{1} をインストール済み'
    ['更新']='更新'
    ['開機自動啟動']='自動起動'
    ['離開']='終了'
  )
}

texts_zh_Hans() {
  T=(
    ['無法建立暫存目錄。']='无法创建临时目录。'
    ['這個腳本只支援 Linux。']='这个脚本只支持 Linux。'
    ['請用 root 執行（例如：sudo kanade-manager {1}）。']='请用 root 执行（例如：sudo kanade-manager {1}）。'
    ['目前只提供 amd64 和 arm64 的版本，這台機器是 {1}。可以從原始碼編譯：https://github.com/{2}']='目前只提供 amd64 和 arm64 的版本，这台机器是 {1}。可以从源代码编译：https://github.com/{2}'
    ['KANADE_INIT 只能是 systemd、openrc、sysv 或 none。']='KANADE_INIT 只能是 systemd、openrc、sysv 或 none。'
    ['缺少：{1}。請先安裝後再執行。']='缺少：{1}。请先安装后再执行。'
    ['下載 aria2 靜態版（約 6 MB）……']='下载 aria2 静态版（约 6 MB）……'
    ['下載 aria2 失敗。']='下载 aria2 失败。'
    ['aria2 校驗失敗（SHA-256 不符），沒有安裝。請重試，或換一個代理。']='aria2 校验失败（SHA-256 不符），没有安装。请重试，或换一个代理。'
    ['無法解開 aria2 的 zip 檔：需要 unzip、bsdtar 或 python3 其中之一。']='无法解开 aria2 的 zip 文件：需要 unzip、bsdtar 或 python3 其中之一。'
    ['下載的 aria2 無法在這台機器執行。']='下载的 aria2 无法在这台机器运行。'
    ['已安裝 aria2：{1}/tools/aria2/aria2c']='已安装 aria2：{1}/tools/aria2/aria2c'
    ['{1} 所在的磁碟剩不到 600 MB，沒有下載 FFmpeg。']='{1} 所在的磁盘剩余不到 600 MB，没有下载 FFmpeg。'
    ['下載 FFmpeg {1} 靜態版（約 150 MB）……']='下载 FFmpeg {1} 静态版（约 150 MB）……'
    ['下載 FFmpeg 失敗。']='下载 FFmpeg 失败。'
    ['FFmpeg 校驗失敗（SHA-256 不符），沒有安裝。請重試，或換一個代理。']='FFmpeg 校验失败（SHA-256 不符），没有安装。请重试，或换一个代理。'
    ['解壓縮 FFmpeg……']='解压 FFmpeg……'
    ['無法解壓縮 FFmpeg：需要 xz 或 python3。']='无法解压 FFmpeg：需要 xz 或 python3。'
    ['下載的 FFmpeg 無法在這台機器執行（需要 glibc 2.28 以上）。']='下载的 FFmpeg 无法在这台机器运行（需要 glibc 2.28 以上）。'
    ['已安裝 FFmpeg：{1}/tools/ffmpeg/bin/ffmpeg']='已安装 FFmpeg：{1}/tools/ffmpeg/bin/ffmpeg'
    ['Kanade 用 aria2 下載 BitTorrent，用 FFmpeg 轉檔與切割 CUE 整軌；沒有也能執行，只是少了這些功能。']='Kanade 用 aria2 下载 BitTorrent，用 FFmpeg 转码与切割 CUE 整轨；没有也能运行，只是少了这些功能。'
    ['要用系統的套件管理員安裝{1} 嗎？']='要用系统的软件包管理器安装{1} 吗？'
    ['套件管理員裝不了 {1}。']='软件包管理器装不了 {1}。'
    ['可以改用 GitHub 上的靜態版（Kanade 開發時用的同一版），裝在 {1}/tools，解除安裝時一併移除。']='可以改用 GitHub 上的静态版（Kanade 开发时用的同一版），装在 {1}/tools，卸载时一并移除。'
    ['FFmpeg 要下載約 150 MB，裝好後佔約 330 MB。']='FFmpeg 要下载约 150 MB，装好后占约 330 MB。'
    ['要下載{1} 的靜態版嗎？']='要下载{1} 的静态版吗？'
    ['沒有 aria2c：BitTorrent 下載會停用。之後可以用 kanade-manager tools 安裝。']='没有 aria2c：BitTorrent 下载会停用。之后可以用 kanade-manager tools 安装。'
    ['沒有 FFmpeg：APE、WAV、整軌 CUE 等檔案會等到裝了 FFmpeg 再處理。之後可以用 kanade-manager tools 安裝。']='没有 FFmpeg：APE、WAV、整轨 CUE 等文件会等到装了 FFmpeg 再处理。之后可以用 kanade-manager tools 安装。'
    ['還沒有安裝 Kanade（找不到 {1}）。']='还没有安装 Kanade（找不到 {1}）。'
    ['前面是哪一種代理？']='前面是哪一种代理？'
    ['Kanade 用它分辨登入來自哪裡：選錯時，別人可以假冒來源不斷猜密碼；不選時，所有人算同一個來源，']='Kanade 用它分辨登录来自哪里：选错时，别人可以伪造来源不断猜密码；不选时，所有人算同一个来源，'
    ['一個人猜錯幾次密碼就會讓所有人 15 分鐘內無法用密碼登入。']='一个人猜错几次密码就会让所有人 15 分钟内无法用密码登录。'
    ['1) Cloudflare：Cloudflare Tunnel，或經 Cloudflare 代理（橘色雲朵）到這台的 Nginx、Caddy']='1) Cloudflare：Cloudflare Tunnel，或经 Cloudflare 代理（橙色云朵）到这台的 Nginx、Caddy'
    ['2) 這台機器上的 Nginx、Caddy 等（前面沒有 Cloudflare）']='2) 这台机器上的 Nginx、Caddy 等（前面没有 Cloudflare）'
    ['3) 其他或不確定（之後可用 kanade-manager config 設定）']='3) 其他或不确定（之后可用 kanade-manager config 设置）'
    ['請選擇']='请选择'
    ['下載失敗，{1} 秒後重試……']='下载失败，{1} 秒后重试……'
    ['在中國大陸連 GitHub 較慢時，可以用代理（https 開頭、/ 結尾，例如 https://ghproxy.net/）。']='在中国大陆连 GitHub 较慢时，可以用代理（https 开头、/ 结尾，例如 https://ghproxy.net/）。'
    ['GitHub 代理（不用就直接按 Enter）']='GitHub 代理（不用就直接按 Enter）'
    ['代理位址要以 https:// 開頭。']='代理地址要以 https:// 开头。'
    ['下載 {1} ……']='下载 {1} ……'
    ['下載失敗：{1}']='下载失败：{1}'
    ['下載校驗檔失敗。']='下载校验文件失败。'
    ['檔案校驗失敗（SHA-256 不符），已停止。請重試，或換一個代理。']='文件校验失败（SHA-256 不符），已停止。请重试，或换一个代理。'
    ['解壓縮失敗。']='解压失败。'
    ['壓縮檔裡沒有 kanade。']='压缩包里没有 kanade。'
    ['下載的程式無法在這台機器執行。']='下载的程序无法在这台机器运行。'
    ['下載的管理腳本沒有通過檢查，kanade-manager 沒有更新。']='下载的管理脚本没有通过检查，kanade-manager 没有更新。'
    ['這個腳本不完整，kanade-manager 沒有更新。']='这个脚本不完整，kanade-manager 没有更新。'
    ['沒有安裝 kanade-manager：請把這個腳本存成檔案再執行（curl … -o kanade.sh && sudo bash kanade.sh）。']='没有安装 kanade-manager：请把这个脚本存成文件再执行（curl … -o kanade.sh && sudo bash kanade.sh）。'
    ['這台機器沒有 systemd、OpenRC 或 SysV。要加一個 @reboot 排程，開機時自動啟動嗎？']='这台机器没有 systemd、OpenRC 或 SysV。要加一个 @reboot 计划任务，开机时自动启动吗？'
    ['SysV（{1}/{2}）']='SysV（{1}/{2}）'
    ['60 秒內沒有停止，強制結束。']='60 秒内没有停止，强制结束。'
    ['還在啟動（可能正在升級資料庫），繼續等…']='还在启动（可能正在升级数据库），继续等…'
    ['Kanade 已安裝在 {1}（{2}）。要更新請選「更新」。']='Kanade 已安装在 {1}（{2}）。要更新请选“更新”。'
    ['安裝 Kanade']='安装 Kanade'
    ['程式與資料：{1}（資料在 {2}）']='程序与数据：{1}（数据在 {2}）'
    ['服務管理：{1}；以系統帳號 {2} 執行']='服务管理：{1}；以系统账号 {2} 运行'
    ['安裝位置']='安装位置'
    ['安裝位置要用絕對路徑。']='安装位置要用绝对路径。'
    ['安裝位置不能有引號、反斜線、$、%、` 或控制字元（空白、括號和中文都可以）。']='安装位置不能有引号、反斜线、$、%、` 或控制字符（空格、括号和中文都可以）。'
    ['Kanade 怎麼被連到？']='Kanade 怎么被访问？'
    ['1) 透過網域：Cloudflare Tunnel、Nginx、Caddy 等反向代理（建議）']='1) 通过域名：Cloudflare Tunnel、Nginx、Caddy 等反向代理（建议）'
    ['只在本機監聽，由代理提供 https。passkey 需要 https 網域。']='只在本机监听，由代理提供 https。passkey 需要 https 域名。'
    ['2) 直接用 IP 和連接埠']='2) 直接用 IP 和端口'
    ['連 Google Drive 時要多一步（授權後把瀏覽器的網址貼回）；密碼以未加密的 http 傳送，也不能用 passkey。']='连 Google Drive 时要多一步（授权后把浏览器的网址粘贴回来）；密码以未加密的 http 传送，也不能用 passkey。'
    ['連接埠']='端口'
    ['連接埠要是數字。']='端口要是数字。'
    ['公開網址（例如 https://music.example.com）']='公开网址（例如 https://music.example.com）'
    ['請用 KANADE_PUBLIC_URL 指定公開網址。']='请用 KANADE_PUBLIC_URL 指定公开网址。'
    ['連接埠 {1} 已被其他程式使用，請換一個。']='端口 {1} 已被其他程序使用，请换一个。'
    ['管理員帳號']='管理员账号'
    ['下載的管理腳本沒有通過檢查，kanade-manager 不更新。']='下载的管理脚本没有通过检查，kanade-manager 不更新。'
    ['無法建立系統帳號 {1}。']='无法创建系统账号 {1}。'
    ['無法建立 {1}。']='无法创建 {1}。'
    ['無法寫入 {1}（磁碟空間不足？）。']='无法写入 {1}（磁盘空间不足？）。'
    ['無法設定 {1} 的權限。']='无法设置 {1} 的权限。'
    ['設定監聽位址失敗。']='设置监听地址失败。'
    ['設定公開網址失敗。']='设置公开网址失败。'
    ['設定代理失敗。']='设置代理失败。'
    ['找到原有的資料（{1}），沿用其中的曲庫與帳號。']='找到原有的数据（{1}），沿用其中的曲库与账号。'
    ['建立管理員失敗：{1}']='创建管理员失败：{1}'
    ['無法寫入 {1}。']='无法写入 {1}。'
    ['無法建立服務。']='无法创建服务。'
    ['啟動服務……']='启动服务……'
    ['Kanade {1} 安裝完成，已在執行。']='Kanade {1} 安装完成，已在运行。'
    ['Kanade 已安裝，但 30 秒內沒有回應；請用 kanade-manager log 查看記錄。']='Kanade 已安装，但 30 秒内没有响应；请用 kanade-manager log 查看日志。'
    ['網址：{1}/app/']='网址：{1}/app/'
    ['本機：{1}/app/（請把網域的反向代理指到這裡）']='本机：{1}/app/（请把域名的反向代理指到这里）'
    ['帳號：{1}']='账号：{1}'
    ['密碼：{1}']='密码：{1}'
    ['帳號：沿用原有的帳號（忘了密碼可以用 kanade-manager password 重設）']='账号：沿用原有的账号（忘了密码可以用 kanade-manager password 重置）'
    ['資料：{1}']='数据：{1}'
    ['開機自動啟動：已開啟（{1}）']='开机自动启动：已开启（{1}）'
    ['開機自動啟動：沒有設定（可用 kanade-manager autostart 開啟）']='开机自动启动：没有设置（可用 kanade-manager autostart 开启）'
    ['下一步：']='下一步：'
    ['1. 用上面的帳號登入，到「設定 → 音樂存放」選擇音樂要放在哪裡：Google Drive、OneDrive、R2／S3，']='1. 用上面的账号登录，到“设置 → 音乐存放”选择音乐要放在哪里：Google Drive、OneDrive、R2／S3，'
    ['或這台伺服器上的資料夾。']='或这台服务器上的文件夹。'
    ['用 IP 連線 Google Drive 時，授權後瀏覽器會停在打不開的 localhost 頁面，把那個網址貼回 Kanade 就完成了。']='用 IP 连接 Google Drive 时，授权后浏览器会停在打不开的 localhost 页面，把那个网址粘贴回 Kanade 就完成了。'
    ['2. 設好 https 網域（kanade-manager config 修改公開網址）後，可以在「設定 → 帳號」改用 passkey。']='2. 设好 https 域名（kanade-manager config 修改公开网址）后，可以在“设置 → 账号”改用 passkey。'
    ['2. 登入後可以在「設定 → 帳號」改用 passkey。']='2. 登录后可以在“设置 → 账号”改用 passkey。'
    ['這組密碼只顯示這一次；忘了可以用 kanade-manager password 重設。']='这组密码只显示这一次；忘了可以用 kanade-manager password 重置。'
    ['之後輸入 kanade-manager 開啟管理選單。']='之后输入 kanade-manager 打开管理菜单。'
    ['防火牆或雲端安全群組要開放連接埠 {1}。']='防火墙或云端安全组要开放端口 {1}。'
    ['無法下載管理腳本，kanade-manager 沒有更新。']='无法下载管理脚本，kanade-manager 没有更新。'
    ['kanade-manager 已是這個版本的腳本。']='kanade-manager 已是这个版本的脚本。'
    ['已更新 kanade-manager（Kanade 沒有變動，服務沒有重新啟動）。']='已更新 kanade-manager（Kanade 没有变动，服务没有重新启动）。'
    ['沒有設定前面的代理：所有登入都算同一個來源，一個人猜錯幾次密碼就會擋住所有人。請執行 kanade-manager config 選「修改信任的代理」。']='没有设置前面的代理：所有登录都算同一个来源，一个人猜错几次密码就会挡住所有人。请执行 kanade-manager config 选“修改信任的代理”。'
    ['查不到最新版本，請檢查網路或換一個代理。']='查不到最新版本，请检查网络或换一个代理。'
    ['目前版本：{1}；可用版本：{2}']='当前版本：{1}；可用版本：{2}'
    ['已是這個版本，仍要重新安裝嗎？']='已是这个版本，仍要重新安装吗？'
    ['更新會重新啟動服務：播放中的歌會中斷；下載中的任務會在重新啟動後繼續，做種中的任務會結束。']='更新会重新启动服务：播放中的歌会中断；下载中的任务会在重新启动后继续，做种中的任务会结束。'
    ['繼續更新嗎？']='继续更新吗？'
    ['下載到的程式是 {1}，不是 {2}，沒有更新。剛發佈新版時 GitHub 可能還在提供舊的檔案，請過幾分鐘再試。']='下载到的程序是 {1}，不是 {2}，没有更新。刚发布新版时 GitHub 可能还在提供旧的文件，请过几分钟再试。'
    ['無法寫入 {1}.new（磁碟空間不足？），沒有更新。']='无法写入 {1}.new（磁盘空间不足？），没有更新。'
    ['無法建立 {1}/backups，沒有更新。']='无法创建 {1}/backups，没有更新。'
    ['無法停止服務，沒有更新。']='无法停止服务，没有更新。'
    ['更新前備份資料庫失敗，沒有更新；服務已用 {1} 重新啟動。']='更新前备份数据库失败，没有更新；服务已用 {1} 重新启动。'
    ['已備份資料庫：{1}']='已备份数据库：{1}'
    ['無法替換程式（磁碟空間不足？），沒有更新；服務已用 {1} 重新啟動。']='无法替换程序（磁盘空间不足？），没有更新；服务已用 {1} 重新启动。'
    ['已更新到 {1}。']='已更新到 {1}。'
    ['無法下載這個版本的管理腳本，kanade-manager 沒有更新；之後可再執行 kanade-manager update。']='无法下载这个版本的管理脚本，kanade-manager 没有更新；之后可再执行 kanade-manager update。'
    ['kanade-manager 仍是原本的版本；之後可再執行 kanade-manager update。']='kanade-manager 仍是原本的版本；之后可再执行 kanade-manager update。'
    ['新版本沒有正常啟動，退回 {1}。']='新版本没有正常启动，退回 {1}。'
    ['無法停止服務，沒有退回：{1} 仍是 {2}，舊的程式在 {1}.old。請先執行 kanade-manager stop，再執行 mv -f {1}.old {1}；新版本若已升級資料庫，再執行 kanade-manager restore 選 {3}，最後啟動。']='无法停止服务，没有退回：{1} 仍是 {2}，旧的程序在 {1}.old。请先执行 kanade-manager stop，再执行 mv -f {1}.old {1}；新版本若已升级数据库，再执行 kanade-manager restore 选 {3}，最后启动。'
    ['新版本已把資料庫升級（schema {1} → {2}），{3} 無法使用它，但換回更新前的備份失敗（磁碟空間不足？），所以沒有退回：{4} 仍是 {5}，舊的程式在 {4}.old。請在服務停止時執行 mv -f {4}.old {4}，再執行 kanade-manager restore 選 {6}。']='新版本已把数据库升级（schema {1} → {2}），{3} 无法使用它，但换回更新前的备份失败（磁盘空间不足？），所以没有退回：{4} 仍是 {5}，旧的程序在 {4}.old。请在服务停止时执行 mv -f {4}.old {4}，再执行 kanade-manager restore 选 {6}。'
    ['無法放回舊的程式（{1}.old），請手動處理。資料庫更新前的備份在 {2}。']='无法放回旧的程序（{1}.old），请手动处理。数据库更新前的备份在 {2}。'
    ['新版本已把資料庫升級（schema {1} → {2}），{3} 無法使用它：已換回更新前的備份。新版本留下的資料庫另存為 {4}。']='新版本已把数据库升级（schema {1} → {2}），{3} 无法使用它：已换回更新前的备份。新版本留下的数据库另存为 {4}。'
    ['無法確認新版本有沒有升級資料庫。若 {1} 啟動後顯示資料庫的錯誤，請執行 kanade-manager restore 選 {2}。']='无法确认新版本有没有升级数据库。若 {1} 启动后显示数据库的错误，请执行 kanade-manager restore 选 {2}。'
    ['已退回 {1} 並重新啟動。資料庫更新前的備份在 {2}。']='已退回 {1} 并重新启动。数据库更新前的备份在 {2}。'
    ['放回 {1} 後，無法確認服務正以它運行，請用 kanade-manager log 查看記錄。資料庫更新前的備份在 {2}。']='放回 {1} 后，无法确认服务正以它运行，请用 kanade-manager log 查看日志。数据库更新前的备份在 {2}。'
    ['（曲庫還沒有歌曲）']='（曲库还没有歌曲）'
    ['{1}（{2}）']='{1}（{2}）'
    ['{1}，只讀來源']='{1}，只读来源'
    ['{1}：{2} 首']='{1}：{2} 首'
    ['這會停止並移除 Kanade 的程式與服務。音樂會留在原處：']='这会停止并移除 Kanade 的程序与服务。音乐会留在原处：'
    ['（「設定 → 音樂存放」列出的位置）']='（“设置 → 音乐存放”列出的位置）'
    ['確定要解除安裝嗎？']='确定要卸载吗？'
    ['資料目錄 {1} 有資料庫（帳號、曲庫、雲端的授權）、備份、設定，和還沒匯入的下載與上傳。']='数据目录 {1} 有数据库（账号、曲库、云端的授权）、备份、设置，和还没导入的下载与上传。'
    ['裡面還有這些，不會一起刪除：']='里面还有这些，不会一起删除：'
    ['{1}（{2} 個檔案，{3}）']='{1}（{2} 个文件，{3}）'
    ['要刪除 Kanade 的資料嗎？確定刪除請輸入 DELETE']='要删除 Kanade 的数据吗？确定删除请输入 DELETE'
    ['上面列出的檔案還在。連它們也刪除的話，裡面的音樂無法復原。']='上面列出的文件还在。连它们也删除的话，里面的音乐无法恢复。'
    ['要保留請直接按 Enter；確定連音樂一起刪除請輸入 DELETE MUSIC']='要保留请直接按 Enter；确定连音乐一起删除请输入 DELETE MUSIC'
    ['已解除安裝。']='已卸载。'
    ['資料保留在 {1}；重新安裝到同一個位置時會繼續使用。']='数据保留在 {1}；重新安装到同一个位置时会继续使用。'
    ['音樂和其他檔案保留在 {1}（要用 root 查看）。']='音乐和其他文件保留在 {1}（要用 root 查看）。'
    ['版本：{1}']='版本：{1}'
    ['位置：{1}（資料 {2}，{3}）']='位置：{1}（数据 {2}，{3}）'
    ['公開網址：{1}']='公开网址：{1}'
    ['監聽：{1}']='监听：{1}'
    ['服務管理：{1}']='服务管理：{1}'
    ['開機自動啟動：已關閉']='开机自动启动：已关闭'
    ['狀態：{1}']='状态：{1}'
    ['執行中']='运行中'
    ['執行中，但沒有回應']='运行中，但没有响应'
    ['已停止']='已停止'
    ['沒有（BitTorrent 下載停用；可用 kanade-manager tools 安裝）']='没有（BitTorrent 下载停用；可用 kanade-manager tools 安装）'
    ['沒有（轉檔與 CUE 切割停用；可用 kanade-manager tools 安裝）']='没有（转码与 CUE 切割停用；可用 kanade-manager tools 安装）'
    ['aria2：{1}']='aria2：{1}'
    ['FFmpeg：{1}']='FFmpeg：{1}'
    ['已在執行。']='已在运行。'
    ['已啟動：{1}/app/']='已启动：{1}/app/'
    ['啟動後沒有回應，請查看記錄。']='启动后没有响应，请查看日志。'
    ['已停止。']='已停止。'
    ['已重新啟動。']='已重新启动。'
    ['重新啟動後沒有回應，請查看記錄。']='重新启动后没有响应，请查看日志。'
    ['這台機器沒有 systemd、OpenRC、SysV 或 cron，無法設定開機自動啟動；請用這台機器（或容器平台）的方式在開機時執行 kanade-manager start。']='这台机器没有 systemd、OpenRC、SysV 或 cron，无法设置开机自动启动；请用这台机器（或容器平台）的方式在开机时执行 kanade-manager start。'
    ['要關閉開機自動啟動嗎？']='要关闭开机自动启动吗？'
    ['開機自動啟動：已關閉（{1}）']='开机自动启动：已关闭（{1}）'
    ['要開啟開機自動啟動嗎？']='要开启开机自动启动吗？'
    ['已開啟開機自動啟動（{1}）。']='已开启开机自动启动（{1}）。'
    ['無法開啟開機自動啟動。']='无法开启开机自动启动。'
    ['無法關閉開機自動啟動。']='无法关闭开机自动启动。'
    ['已關閉開機自動啟動。服務照常執行；機器重新開機後要自己啟動（kanade-manager start）。']='已关闭开机自动启动。服务照常运行；机器重新开机后要自己启动（kanade-manager start）。'
    ['用法：kanade-manager autostart [on|off]']='用法：kanade-manager autostart [on|off]'
    ['還沒有記錄（{1}）。']='还没有日志（{1}）。'
    ['（持續查看：kanade-manager log -f）']='（持续查看：kanade-manager log -f）'
    ['要重設哪個帳號的密碼']='要重置哪个账号的密码'
    ['隨機產生新密碼嗎？（選 n 自己輸入）']='随机生成新密码吗？（选 n 自己输入）'
    ['新密碼（至少 10 個字元）: ']='新密码（至少 10 个字符）: '
    ['密碼至少要 10 個字元。']='密码至少要 10 个字符。'
    ['已重設 {1} 的密碼，所有登入都已登出。']='已重置 {1} 的密码，所有登录都已退出。'
    ['新密碼：{1}']='新密码：{1}'
    ['重設失敗（帳號 {1} 存在嗎？）。']='重置失败（账号 {1} 存在吗？）。'
    ['備份失敗。']='备份失败。'
    ['已備份：{1}']='已备份：{1}'
    ['備份有帳號、曲庫與雲端的授權，不含音樂。音樂在：']='备份有账号、曲库与云端的授权，不含音乐。音乐在：'
    ['伺服器也會每天備份一份到「設定 → 音樂存放」選的位置（預設是 Google Drive 的 Kanade/backups），保留 14 份。']='服务器也会每天备份一份到“设置 → 音乐存放”选的位置（默认是 Google Drive 的 Kanade/backups），保留 14 份。'
    ['{1} 裡沒有備份。Google Drive 的 Kanade/backups 裡有每天的備份：下載一份放進 {1} 再執行一次。']='{1} 里没有备份。Google Drive 的 Kanade/backups 里有每天的备份：下载一份放进 {1} 再执行一次。'
    ['要用 Google Drive 上的備份（Kanade/backups，每天一份）：先下載放進 {1}。']='要用 Google Drive 上的备份（Kanade/backups，每天一份）：先下载放进 {1}。'
    ['更新失敗的版本留下的，舊版本不能用']='更新失败的版本留下的，旧版本不能用'
    ['還原前就無法讀取的']='还原前就无法读取的'
    ['{1}) {2}（{3}）{4}']='{1}) {2}（{3}）{4}'
    ['要還原哪一個']='要还原哪一个'
    ['沒有這個選項。']='没有这个选项。'
    ['{1} 不是 SQLite 資料庫，沒有還原。']='{1} 不是 SQLite 数据库，没有还原。'
    ['還原會以 {1} 取代目前的資料庫；之後的變更（新匯入、播放記錄等）都會消失。目前的資料庫會先另存一份。']='还原会以 {1} 取代当前的数据库；之后的变更（新导入、播放记录等）都会消失。当前的数据库会先另存一份。'
    ['確定還原嗎？']='确定还原吗？'
    ['讀不了目前的資料庫（損壞、不見了，或由較新的版本升級過），改為原樣保留它的檔案。']='读不了当前的数据库（损坏、不见了，或由较新的版本升级过），改为原样保留它的文件。'
    ['無法停止服務，沒有還原。']='无法停止服务，没有还原。'
    ['無法複製備份或保留目前的資料庫（磁碟空間不足？），沒有還原。']='无法复制备份或保留当前的数据库（磁盘空间不足？），没有还原。'
    ['無法複製備份（磁碟空間不足？），沒有還原。']='无法复制备份（磁盘空间不足？），没有还原。'
    ['無法替換資料庫，沒有還原；服務已用原本的資料庫重新啟動。']='无法替换数据库，没有还原；服务已用原本的数据库重新启动。'
    ['已還原並重新啟動。']='已还原并重新启动。'
    ['已還原，但服務沒有回應，請用 kanade-manager log 查看記錄。']='已还原，但服务没有响应，请用 kanade-manager log 查看日志。'
    ['原本的資料庫存為 {1}。']='原本的数据库存为 {1}。'
    ['（無）']='（无）'
    ['信任的代理：{1}']='信任的代理：{1}'
    ['1) 修改公開網址']='1) 修改公开网址'
    ['2) 修改監聽位址']='2) 修改监听地址'
    ['3) 修改信任的代理']='3) 修改信任的代理'
    ['0) 返回']='0) 返回'
    ['新的公開網址（例如 https://music.example.com）']='新的公开网址（例如 https://music.example.com）'
    ['新的監聽位址（只給本機用 127.0.0.1:8080；對外 0.0.0.0:8080）']='新的监听地址（只给本机用 127.0.0.1:8080；对外 0.0.0.0:8080）'
    ['已修改。']='已修改。'
    ['已連線 Google Drive 的話：重新導向 URI 可能也變了，重新啟動後到「設定 → 更換用戶端」查看，加到 Google Cloud 的 OAuth 用戶端。']='已连接 Google Drive 的话：重定向 URI 可能也变了，重新启动后到“设置 → 更换客户端”查看，加到 Google Cloud 的 OAuth 客户端。'
    ['現在重新啟動套用嗎？']='现在重新启动应用吗？'
    ['aria2 和 FFmpeg 都有了：{1}、{2}']='aria2 和 FFmpeg 都有了：{1}、{2}'
    ['重新啟動後才會用到：播放中的歌會中斷；下載中的任務會在重新啟動後繼續，做種中的任務會結束。']='重新启动后才会用到：播放中的歌会中断；下载中的任务会在重新启动后继续，做种中的任务会结束。'
    ['現在重新啟動嗎？']='现在重新启动吗？'
    ['下次啟動時會用到。']='下次启动时会用到。'
    ['語言只能是 zh-Hant、zh-Hans、en 或 ja。']='语言只能是 zh-Hant、zh-Hans、en 或 ja。'
    ['還沒有安裝 Kanade：這次先用這個語言，從選單安裝時會記住。']='还没有安装 Kanade：这次先用这个语言，从菜单安装时会记住。'
    ['之後都用這個語言。']='之后都用这个语言。'
    ['已安裝的版本：要用 sudo 才看得到（sudo kanade-manager version）']='已安装的版本：要用 sudo 才看得到（sudo kanade-manager version）'
    ['已安裝：{1}（{2}）']='已安装：{1}（{2}）'
    ['尚未安裝']='尚未安装'
    ['（查詢失敗）']='（查询失败）'
    ['最新版本：{1}']='最新版本：{1}'
    ['Kanade 管理腳本']='Kanade 管理脚本'
    ['用法：kanade-manager [指令]   （不帶指令時顯示選單）']='用法：kanade-manager [命令]   （不带命令时显示菜单）'
    ['安裝']='安装'
    ['更新到最新版本（kanade-manager 一併更新）']='更新到最新版本（kanade-manager 一并更新）'
    ['解除安裝']='卸载'
    ['狀態']='状态'
    ['啟動']='启动'
    ['停止']='停止'
    ['重新啟動']='重新启动'
    ['查看記錄']='查看日志'
    ['開機自動啟動（不帶參數時顯示目前設定並詢問）']='开机自动启动（不带参数时显示当前设置并询问）'
    ['重設密碼']='重置密码'
    ['修改網址與監聽位址']='修改网址与监听地址'
    ['備份資料庫']='备份数据库'
    ['還原資料庫']='还原数据库'
    ['安裝 aria2 與 FFmpeg']='安装 aria2 与 FFmpeg'
    ['這個工具的語言']='这个工具的语言'
    ['版本']='版本'
    ['說明']='说明'
    ['只有這一次用這個語言']='只有这一次用这个语言'
    ['專案：{1}']='项目：{1}'
    ['Kanade 管理選單']='Kanade 管理菜单'
    ['已安裝 {1}']='已安装 {1}'
    ['更新']='更新'
    ['開機自動啟動']='开机自动启动'
    ['離開']='退出'
  )
}

main() {
  local once=""
  local -a args=()
  while [ $# -gt 0 ]; do
    case "$1" in
    --lang)
      once="${2:-?}"
      [ $# -lt 2 ] || shift
      ;;
    --lang=*) once="${1#--lang=}" ;;
    *) args+=("$1") ;;
    esac
    shift
  done
  set -- ${args[@]+"${args[@]}"}
  load_state
  choose_lang "${KANADE_LANG:-}" "$once"
  check_linux
  case "${1:-}" in
  help | -h | --help | version) ;;
  *) check_root "$@" ;; # the data directory belongs to the service account
  esac
  case "${1:-}" in
  install) do_install ;;
  update | upgrade) do_update ;;
  uninstall | remove) do_uninstall ;;
  status) do_status ;;
  start) do_start ;;
  stop) do_stop ;;
  restart) do_restart ;;
  log | logs) do_log "${2:-}" ;;
  autostart) do_autostart "${2:-}" ;;
  password | passwd) do_password "${2:-}" ;;
  backup) do_backup ;;
  restore) do_restore ;;
  config) do_config ;;
  tools) do_tools ;;
  language | lang) do_language "${2:-}" ;;
  version) do_version ;;
  help | -h | --help) usage ;;
  "") menu ;;
  *)
    usage
    exit 2
    ;;
  esac
}

main "$@"
