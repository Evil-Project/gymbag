#!/bin/sh
set -eu

# Gymbag installer script
# Usage:
#   curl -fsSL https://gymbag.evilneuro.org/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/Evil-Project/gymbag/main/install.sh | sh

DEFAULT_REPO="Evil-Project/gymbag"

usage() {
  cat <<'EOF'
Gymbag installer

Usage:
  curl -fsSL https://gymbag.evilneuro.org/install.sh | sh
  curl -fsSL https://raw.githubusercontent.com/Evil-Project/gymbag/main/install.sh | sh
  sh install.sh [options]

Options:
  -v, --version <ver>    Install a specific version or tag (e.g. 0.2.0 or v0.2.0; default: latest)
  -b, --bin-dir <dir>    Target installation directory
      --system           Install system-wide to /usr/local/bin (uses sudo/doas if needed)
      --user             Install for the current user to ~/.local/bin
      --repo <owner/rep> GitHub repository (default: Evil-Project/gymbag)
      --base-url <url>   Override release base URL (default: https://github.com/<repo>)
      --no-verify        Skip SHA-256 checksum verification
      --no-setcap        Skip setting cap_net_bind_service=+ep on Linux
      --dry-run          Print resolved version, URL, and target path without downloading
  -q, --quiet            Suppress informational output
  -h, --help             Show this help message

Environment variables:
  GYMBAG_VERSION         Same as --version
  GYMBAG_INSTALL_DIR     Same as --bin-dir
  GYMBAG_SYSTEM          Set to 1 for --system
  GYMBAG_USER            Set to 1 for --user
  GYMBAG_REPO            Same as --repo
  GYMBAG_BASE_URL        Same as --base-url
  GYMBAG_OS              Override detected OS (linux, darwin, freebsd, openbsd, netbsd, windows)
  GYMBAG_ARCH            Override detected architecture (amd64, arm64)
  GYMBAG_NO_VERIFY       Set to 1 for --no-verify
  GYMBAG_NO_SETCAP       Set to 1 for --no-setcap
  GYMBAG_DRY_RUN         Set to 1 for --dry-run
  GYMBAG_QUIET           Set to 1 for --quiet
EOF
}

log() {
  if [ "${QUIET:-0}" -eq 0 ]; then
    printf '%s\n' "$*"
  fi
}

warn() {
  printf 'Warning: %s\n' "$*" >&2
}

fail() {
  printf 'Error: %s\n' "$*" >&2
  exit 1
}

need_cmd() {
  command -v "$1" >/dev/null 2>&1
}

is_truthy() {
  case "${1:-}" in
    1|true|TRUE|yes|YES|on|ON) return 0 ;;
    *) return 1 ;;
  esac
}

detect_downloader() {
  if need_cmd curl; then
    DOWNLOADER="curl"
  elif need_cmd wget; then
    DOWNLOADER="wget"
  elif need_cmd fetch; then
    DOWNLOADER="fetch"
  else
    fail "A download tool (curl, wget, or fetch) is required."
  fi
}

# curl_get runs curl, refusing redirects to plain HTTP and TLS older than 1.2 when the release URL is HTTPS.
curl_get() {
  if [ "${HTTPS_ONLY:-0}" -eq 1 ]; then
    curl --proto '=https' --tlsv1.2 "$@"
  else
    curl "$@"
  fi
}

# https_log_ok checks the response log of `wget -S` or `fetch -v` (file $1) for an HTTPS download: it fails when a
# redirect left HTTPS, or when the log shows no response at all, so a tool whose log can't be read fails closed.
https_log_ok() {
  awk '
    { line = tolower($0) }
    line ~ /^[[:space:]]*http\/[0-9.]+[[:space:]]+[0-9][0-9][0-9]/ { seen = 1 }
    line ~ /^--[0-9-]+ [0-9:]+--  / { seen = 1; if (line !~ /^--[0-9-]+ [0-9:]+--  https:\/\//) bad = 1 }
    line ~ /^requesting / { seen = 1; if (line !~ /^requesting https:\/\//) bad = 1 }
    line ~ /^[[:space:]]*location:[[:space:]]*[a-z][a-z0-9+.-]*:/ && line !~ /^[[:space:]]*location:[[:space:]]*https:/ { bad = 1 }
    line ~ /^[0-9]+ redirect to [a-z][a-z0-9+.-]*:/ && line !~ /^[0-9]+ redirect to https:/ { bad = 1 }
    END { if (bad || !seen) exit 1; exit 0 }
  ' "$1"
}

# logged_download URL DEST CHECK CMD... runs a wget or fetch download (CMD writes to DEST) in the C locale, with
# its output in a log that is printed if the download fails. With CHECK=log-check and an HTTPS release URL, it also
# rejects the download afterwards if the log shows a redirect away from HTTPS: GNU and BusyBox wget and FreeBSD
# fetch can't refuse such redirects themselves, unlike curl --proto-redir (implied by --proto) and Wget2
# --https-only. The C locale keeps wget's own messages ("Location: ... [following]") in English for the check.
logged_download() {
  ld_url="$1"
  ld_dest="$2"
  ld_check="$3"
  shift 3
  ld_log="$(mktemp 2>/dev/null || mktemp -t gymbag-dl)" || return 1
  if ! LC_ALL=C "$@" >"$ld_log" 2>&1; then
    cat "$ld_log" >&2
    rm -f "$ld_log"
    return 1
  fi
  if [ "$ld_check" = log-check ] && [ "${HTTPS_ONLY:-0}" -eq 1 ] && ! https_log_ok "$ld_log"; then
    rm -f "$ld_log" "$ld_dest"
    warn "Refusing ${ld_url}: the download was redirected away from HTTPS, or its redirects could not be checked. Install curl, or use a release URL that stays on HTTPS."
    return 1
  fi
  rm -f "$ld_log"
}

is_wget2() {
  wget --version 2>/dev/null | head -n 1 | grep -q 'Wget2'
}

download_file() {
  dl_url="$1"
  dl_dest="$2"
  case "$DOWNLOADER" in
    curl)
      curl_get -fsSL --retry 3 --retry-delay 1 -o "$dl_dest" "$dl_url"
      ;;
    wget)
      if [ "${HTTPS_ONLY:-0}" -eq 1 ] && is_wget2; then
        # Wget2 refuses redirects away from HTTPS itself, but then exits 0 without a file, so check that one arrived.
        logged_download "$dl_url" "$dl_dest" no-log-check wget --https-only -O "$dl_dest" "$dl_url" || return 1
        if [ ! -s "$dl_dest" ]; then
          warn "Refusing ${dl_url}: the download was redirected away from HTTPS."
          return 1
        fi
      else
        logged_download "$dl_url" "$dl_dest" log-check wget -S -O "$dl_dest" "$dl_url"
      fi
      ;;
    fetch)
      logged_download "$dl_url" "$dl_dest" log-check fetch -v -o "$dl_dest" "$dl_url"
      ;;
  esac
}

download_stdout() {
  dl_url="$1"
  case "$DOWNLOADER" in
    curl)
      curl_get -fsSL --retry 3 --retry-delay 1 "$dl_url"
      ;;
    *)
      # Check the download before printing any of it.
      ds_tmp="$(mktemp 2>/dev/null || mktemp -t gymbag-dl)" || return 1
      if download_file "$dl_url" "$ds_tmp"; then
        cat "$ds_tmp"
        ds_rc=0
      else
        ds_rc=1
      fi
      rm -f "$ds_tmp"
      return "$ds_rc"
      ;;
  esac
}

detect_os() {
  if [ -n "${GYMBAG_OS:-}" ]; then
    OS_RAW="$GYMBAG_OS"
  else
    OS_RAW="$(uname -s)"
  fi

  OS_LOWER="$(printf '%s' "$OS_RAW" | tr '[:upper:]' '[:lower:]')"
  case "$OS_LOWER" in
    linux*)
      OS="linux"
      ARCHIVE_EXT="tar.gz"
      BIN_NAME="gymbag"
      ;;
    darwin*)
      OS="darwin"
      ARCHIVE_EXT="tar.gz"
      BIN_NAME="gymbag"
      ;;
    freebsd*)
      OS="freebsd"
      ARCHIVE_EXT="tar.gz"
      BIN_NAME="gymbag"
      ;;
    openbsd*)
      OS="openbsd"
      ARCHIVE_EXT="tar.gz"
      BIN_NAME="gymbag"
      ;;
    netbsd*)
      OS="netbsd"
      ARCHIVE_EXT="tar.gz"
      BIN_NAME="gymbag"
      ;;
    mingw*|msys*|cygwin*|windows*)
      OS="windows"
      ARCHIVE_EXT="zip"
      BIN_NAME="gymbag.exe"
      ;;
    *)
      fail "Unsupported operating system: ${OS_RAW}"
      ;;
  esac
}

detect_arch() {
  if [ -n "${GYMBAG_ARCH:-}" ]; then
    ARCH_RAW="$GYMBAG_ARCH"
  else
    ARCH_RAW="$(uname -m)"
    if [ "$OS" = "darwin" ] && [ "$ARCH_RAW" = "x86_64" ] && need_cmd sysctl; then
      if [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || printf '0')" = "1" ]; then
        ARCH_RAW="arm64"
      fi
    fi
  fi

  ARCH_LOWER="$(printf '%s' "$ARCH_RAW" | tr '[:upper:]' '[:lower:]')"
  case "$ARCH_LOWER" in
    x86_64|amd64|x64)
      ARCH="amd64"
      ;;
    arm64|aarch64|armv8*)
      ARCH="arm64"
      ;;
    *)
      fail "Unsupported CPU architecture: ${ARCH_RAW}"
      ;;
  esac
}

extract_tag_from_url() {
  raw_url="$1"
  case "$raw_url" in
    */releases/tag/*)
      tag_part="${raw_url##*/releases/tag/}"
      tag_part="${tag_part%%\?*}"
      tag_part="${tag_part%%#*}"
      tag_part="${tag_part%/}"
      printf '%s' "$tag_part"
      ;;
    *)
      printf ''
      ;;
  esac
}

resolve_latest_tag() {
  latest_url="${RELEASE_ROOT}/releases/latest"
  resolved_tag=""

  case "$DOWNLOADER" in
    curl)
      effective_url="$(curl_get -fsSL -o /dev/null -w '%{url_effective}' "$latest_url" 2>/dev/null || true)"
      resolved_tag="$(extract_tag_from_url "$effective_url")"
      ;;
    wget)
      loc_line="$(wget --max-redirect=0 -S -O /dev/null "$latest_url" 2>&1 | awk 'BEGIN{IGNORECASE=1} /^[[:space:]]*location:/ {print $2; exit}' | tr -d '\r' || true)"
      resolved_tag="$(extract_tag_from_url "$loc_line")"
      ;;
  esac

  if [ -z "$resolved_tag" ] && [ "$BASE_URL_OVERRIDDEN" -eq 0 ]; then
    api_url="https://api.github.com/repos/${REPO}/releases/latest"
    api_body="$(download_stdout "$api_url" 2>/dev/null || true)"
    if [ -n "$api_body" ]; then
      resolved_tag="$(printf '%s' "$api_body" | tr '\n' ' ' | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')"
    fi
  fi

  if [ -z "$resolved_tag" ]; then
    fail "Unable to resolve latest release tag from ${latest_url}. Specify --version <ver> explicitly."
  fi

  validate_tag "$resolved_tag"
  TAG="$resolved_tag"
}

validate_tag() {
  check_tag="$1"
  if [ -z "$check_tag" ]; then
    fail "Resolved release tag is empty."
  fi
  case "$check_tag" in
    */*|*[[:space:]]*)
      fail "Invalid release tag: ${check_tag}"
      ;;
  esac
}

resolve_version() {
  req_ver="$VERSION_INPUT"
  if [ -z "$req_ver" ] || [ "$req_ver" = "latest" ]; then
    resolve_latest_tag
  else
    case "$req_ver" in
      v*) TAG="$req_ver" ;;
      *) TAG="v${req_ver}" ;;
    esac
    validate_tag "$TAG"
  fi
  VERSION_NUM="${TAG#v}"
}

compute_sha256() {
  file_path="$1"
  if need_cmd sha256sum; then
    sha256sum "$file_path" | awk '{print $1}'
  elif need_cmd shasum; then
    shasum -a 256 "$file_path" | awk '{print $1}'
  elif need_cmd sha256; then
    sha256 -q "$file_path"
  elif need_cmd cksum; then
    cksum -a sha256 -q "$file_path"
  elif need_cmd openssl; then
    openssl dgst -sha256 "$file_path" | awk '{print $NF}'
  else
    fail "No SHA-256 checksum tool found (sha256sum, shasum, sha256, cksum, or openssl). Re-run with --no-verify to skip verification."
  fi
}

verify_checksum() {
  archive_path="$1"
  checksums_path="$2"
  expected_sum="$(awk -v f="$ARCHIVE_NAME" '$2 == f || $2 == ("*" f) { print $1; exit }' "$checksums_path")"
  if [ -z "$expected_sum" ]; then
    fail "Checksum entry for ${ARCHIVE_NAME} not found in checksums.txt."
  fi

  actual_sum="$(compute_sha256 "$archive_path")"
  expected_lower="$(printf '%s' "$expected_sum" | tr '[:upper:]' '[:lower:]')"
  actual_lower="$(printf '%s' "$actual_sum" | tr '[:upper:]' '[:lower:]')"

  if [ "$expected_lower" != "$actual_lower" ]; then
    fail "SHA-256 checksum mismatch for ${ARCHIVE_NAME}: expected ${expected_lower}, got ${actual_lower}"
  fi
}

nearest_existing_dir() {
  probe_dir="$1"
  while [ ! -d "$probe_dir" ]; do
    parent_dir="$(dirname "$probe_dir")"
    if [ "$parent_dir" = "$probe_dir" ]; then
      break
    fi
    probe_dir="$parent_dir"
  done
  printf '%s' "$probe_dir"
}

choose_install_dir() {
  if [ -n "$BIN_DIR_INPUT" ]; then
    INSTALL_DIR="$BIN_DIR_INPUT"
  elif [ "$MODE_SYSTEM" -eq 1 ]; then
    INSTALL_DIR="/usr/local/bin"
  elif [ "$MODE_USER" -eq 1 ]; then
    [ -n "${HOME:-}" ] || fail "HOME is not set; specify --bin-dir explicitly."
    INSTALL_DIR="${HOME}/.local/bin"
  elif [ "$(id -u)" -eq 0 ]; then
    INSTALL_DIR="/usr/local/bin"
  elif [ -d "/usr/local/bin" ] && [ -w "/usr/local/bin" ]; then
    INSTALL_DIR="/usr/local/bin"
  else
    [ -n "${HOME:-}" ] || fail "HOME is not set; specify --bin-dir explicitly."
    INSTALL_DIR="${HOME}/.local/bin"
  fi
}

determine_privilege_cmd() {
  PRIV_CMD=""
  if [ "$(id -u)" -eq 0 ]; then
    return 0
  fi

  if [ -d "$INSTALL_DIR" ]; then
    if [ -w "$INSTALL_DIR" ]; then
      return 0
    fi
  else
    ancestor_dir="$(nearest_existing_dir "$INSTALL_DIR")"
    if [ -w "$ancestor_dir" ]; then
      return 0
    fi
  fi

  if need_cmd sudo; then
    PRIV_CMD="sudo"
  elif need_cmd doas; then
    PRIV_CMD="doas"
  else
    fail "No write permission to ${INSTALL_DIR} and neither sudo nor doas is available. Re-run with --bin-dir \"\${HOME}/.local/bin\" or as root."
  fi
}

run_priv() {
  if [ -n "${PRIV_CMD:-}" ]; then
    "$PRIV_CMD" "$@"
  else
    "$@"
  fi
}

extract_archive() {
  archive_file="$1"
  extract_dir="$2"
  case "$ARCHIVE_EXT" in
    tar.gz)
      need_cmd tar || fail "tar is required to extract ${ARCHIVE_NAME}."
      tar -xzf "$archive_file" -C "$extract_dir"
      ;;
    zip)
      if need_cmd unzip; then
        unzip -q "$archive_file" -d "$extract_dir"
      elif need_cmd tar; then
        tar -xf "$archive_file" -C "$extract_dir"
      elif need_cmd powershell.exe; then
        powershell.exe -NoProfile -Command "Expand-Archive -Path '${archive_file}' -DestinationPath '${extract_dir}' -Force" >/dev/null
      else
        fail "unzip, tar, or PowerShell Expand-Archive is required to extract ${ARCHIVE_NAME}."
      fi
      ;;
    *)
      fail "Unsupported archive format: ${ARCHIVE_EXT}"
      ;;
  esac
}

find_setcap() {
  if need_cmd setcap; then
    command -v setcap
  elif [ -x /sbin/setcap ]; then
    printf '/sbin/setcap'
  elif [ -x /usr/sbin/setcap ]; then
    printf '/usr/sbin/setcap'
  else
    printf ''
  fi
}

cleanup_tmp() {
  if [ -n "${TMP_DIR:-}" ] && [ -d "${TMP_DIR:-}" ]; then
    rm -rf "$TMP_DIR"
  fi
}

path_contains() {
  target_dir="${1%/}"
  case ":${PATH:-}:" in
    *:"${target_dir}":*|*:"${target_dir}/":*) return 0 ;;
    *) return 1 ;;
  esac
}

main() {
  VERSION_INPUT="${GYMBAG_VERSION:-latest}"
  BIN_DIR_INPUT="${GYMBAG_INSTALL_DIR:-}"
  REPO="${GYMBAG_REPO:-$DEFAULT_REPO}"
  BASE_URL_INPUT="${GYMBAG_BASE_URL:-}"
  MODE_SYSTEM=0
  MODE_USER=0
  NO_VERIFY=0
  NO_SETCAP=0
  DRY_RUN=0
  QUIET=0

  if is_truthy "${GYMBAG_SYSTEM:-}"; then MODE_SYSTEM=1; fi
  if is_truthy "${GYMBAG_USER:-}"; then MODE_USER=1; fi
  if is_truthy "${GYMBAG_NO_VERIFY:-}"; then NO_VERIFY=1; fi
  if is_truthy "${GYMBAG_NO_SETCAP:-}"; then NO_SETCAP=1; fi
  if is_truthy "${GYMBAG_DRY_RUN:-}"; then DRY_RUN=1; fi
  if is_truthy "${GYMBAG_QUIET:-}"; then QUIET=1; fi

  while [ "$#" -gt 0 ]; do
    case "$1" in
      -v|--version)
        [ "$#" -ge 2 ] || fail "Missing value for $1"
        VERSION_INPUT="$2"
        shift 2
        ;;
      --version=*)
        VERSION_INPUT="${1#*=}"
        shift
        ;;
      -b|--bin-dir)
        [ "$#" -ge 2 ] || fail "Missing value for $1"
        BIN_DIR_INPUT="$2"
        shift 2
        ;;
      --bin-dir=*)
        BIN_DIR_INPUT="${1#*=}"
        shift
        ;;
      --system)
        MODE_SYSTEM=1
        MODE_USER=0
        shift
        ;;
      --user)
        MODE_USER=1
        MODE_SYSTEM=0
        shift
        ;;
      --repo)
        [ "$#" -ge 2 ] || fail "Missing value for $1"
        REPO="$2"
        shift 2
        ;;
      --repo=*)
        REPO="${1#*=}"
        shift
        ;;
      --base-url)
        [ "$#" -ge 2 ] || fail "Missing value for $1"
        BASE_URL_INPUT="$2"
        shift 2
        ;;
      --base-url=*)
        BASE_URL_INPUT="${1#*=}"
        shift
        ;;
      --no-verify)
        NO_VERIFY=1
        shift
        ;;
      --no-setcap)
        NO_SETCAP=1
        shift
        ;;
      --dry-run)
        DRY_RUN=1
        shift
        ;;
      -q|--quiet)
        QUIET=1
        shift
        ;;
      -h|--help)
        usage
        exit 0
        ;;
      *)
        fail "Unknown option: $1 (run with --help for usage)"
        ;;
    esac
  done

  if [ "$MODE_SYSTEM" -eq 1 ] && [ "$MODE_USER" -eq 1 ]; then
    fail "--system and --user cannot be used together."
  fi

  if [ -n "$BASE_URL_INPUT" ]; then
    BASE_URL_OVERRIDDEN=1
    RELEASE_ROOT="${BASE_URL_INPUT%/}"
  else
    BASE_URL_OVERRIDDEN=0
    RELEASE_ROOT="https://github.com/${REPO}"
  fi

  case "$RELEASE_ROOT" in
    https://*)
      HTTPS_ONLY=1
      ;;
    *)
      HTTPS_ONLY=0
      warn "Release URL ${RELEASE_ROOT} is not HTTPS; the download and its checksum can be tampered with in transit."
      ;;
  esac

  detect_downloader
  detect_os
  detect_arch
  resolve_version
  choose_install_dir

  ARCHIVE_NAME="gymbag_${VERSION_NUM}_${OS}_${ARCH}.${ARCHIVE_EXT}"
  ARCHIVE_URL="${RELEASE_ROOT}/releases/download/${TAG}/${ARCHIVE_NAME}"
  CHECKSUMS_URL="${RELEASE_ROOT}/releases/download/${TAG}/checksums.txt"
  TARGET_BIN="${INSTALL_DIR%/}/${BIN_NAME}"

  if [ "$DRY_RUN" -eq 1 ]; then
    printf 'Gymbag install plan (dry run):\n'
    printf '  Version:     %s (%s)\n' "$TAG" "$VERSION_NUM"
    printf '  Platform:    %s/%s\n' "$OS" "$ARCH"
    printf '  Archive URL: %s\n' "$ARCHIVE_URL"
    if [ "$NO_VERIFY" -eq 0 ]; then
      printf '  Checksums:   %s\n' "$CHECKSUMS_URL"
    else
      printf '  Checksums:   skipped (--no-verify)\n'
    fi
    printf '  Target path: %s\n' "$TARGET_BIN"
    exit 0
  fi

  determine_privilege_cmd

  TMP_DIR="$(mktemp -d 2>/dev/null || mktemp -d -t gymbag.XXXXXX)"
  trap cleanup_tmp EXIT INT TERM

  ARCHIVE_PATH="${TMP_DIR}/${ARCHIVE_NAME}"
  CHECKSUMS_PATH="${TMP_DIR}/checksums.txt"
  EXTRACT_DIR="${TMP_DIR}/extract"
  mkdir -p "$EXTRACT_DIR"

  log "Downloading Gymbag ${TAG} (${OS}/${ARCH})..."
  download_file "$ARCHIVE_URL" "$ARCHIVE_PATH"

  if [ "$NO_VERIFY" -eq 0 ]; then
    log "Verifying SHA-256 checksum..."
    download_file "$CHECKSUMS_URL" "$CHECKSUMS_PATH"
    verify_checksum "$ARCHIVE_PATH" "$CHECKSUMS_PATH"
  fi

  extract_archive "$ARCHIVE_PATH" "$EXTRACT_DIR"

  EXTRACTED_BIN="${EXTRACT_DIR}/${BIN_NAME}"
  if [ ! -f "$EXTRACTED_BIN" ]; then
    fail "Expected binary ${BIN_NAME} not found inside ${ARCHIVE_NAME}."
  fi

  run_priv mkdir -p "$INSTALL_DIR"
  STAGE_BIN="${INSTALL_DIR%/}/.${BIN_NAME}.tmp.$$"
  if ! (
    run_priv cp "$EXTRACTED_BIN" "$STAGE_BIN" &&
    run_priv chmod 0755 "$STAGE_BIN" &&
    run_priv mv -f "$STAGE_BIN" "$TARGET_BIN"
  ); then
    run_priv rm -f "$STAGE_BIN" 2>/dev/null || true
    fail "Failed to install ${BIN_NAME} to ${TARGET_BIN}."
  fi

  SETCAP_APPLIED=0
  if [ "$OS" = "linux" ] && [ "$NO_SETCAP" -eq 0 ]; then
    if [ "$(id -u)" -eq 0 ] || [ -n "${PRIV_CMD:-}" ]; then
      SETCAP_BIN="$(find_setcap)"
      if [ -n "$SETCAP_BIN" ]; then
        if run_priv "$SETCAP_BIN" 'cap_net_bind_service=+ep' "$TARGET_BIN" 2>/dev/null; then
          SETCAP_APPLIED=1
        fi
      fi
    fi
  fi

  log ""
  log "Installed Gymbag to ${TARGET_BIN}"
  if [ "${QUIET:-0}" -eq 0 ]; then
    "$TARGET_BIN" version || true
  fi

  if ! path_contains "$INSTALL_DIR"; then
    log ""
    log "Add ${INSTALL_DIR} to your PATH:"
    log "  export PATH=\"${INSTALL_DIR}:\$PATH\""
  fi

  if [ "$OS" = "linux" ] && [ "$SETCAP_APPLIED" -eq 0 ] && [ "$NO_SETCAP" -eq 0 ]; then
    log ""
    log "To bind ports 80/443/22 without running as root on Linux:"
    log "  sudo setcap 'cap_net_bind_service=+ep' ${TARGET_BIN}"
  fi

  log ""
  log "Quick start:"
  log "  gymbag init -d app.example.com -u http://localhost:3000"
  log "  gymbag"
}

main "$@"
