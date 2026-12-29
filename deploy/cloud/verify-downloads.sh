#!/bin/sh
# Sourced by bootstrap.sh. Keep the download and install paths testable without
# running any of the host provisioning steps.
validate_pin() { # variable name, optional digest
  case "$2" in
    '') return 0 ;;
    *[!0123456789abcdefABCDEF]*) ;;
    *) [ "${#2}" -eq 64 ] && return 0 ;;
  esac
  printf '[bootstrap] ERROR: %s must contain exactly 64 hexadecimal characters\n' "$1" >&2
  return 1
}

validate_download_pins() {
  validate_pin MYNAH_CORED_SHA256 "${MYNAH_CORED_SHA256:-}" &&
  validate_pin MYNAH_PRESETS_SHA256 "${MYNAH_PRESETS_SHA256:-}" &&
  validate_pin MYNAH_MINICONDA_SHA256 "${MYNAH_MINICONDA_SHA256:-}" &&
  validate_pin MYNAH_OLLAMA_SHA256 "${MYNAH_OLLAMA_SHA256:-}"
}

start_downloads() {
  # Keep cored on the destination filesystem for an atomic rename. mktemp -d
  # creates a private directory without changing the installer's umask.
  download_dir=
  trap 'if [ -n "$download_dir" ]; then rm -rf -- "$download_dir"; fi' 0
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM
  download_dir=$(mktemp -d -- "$PREFIX/bin/.bootstrap.XXXXXXXX") || return 1
  readonly download_dir
}

verify_download() ( # artifact name, staged file or cached cored, optional digest
  [ -n "$3" ] || return 0
  # Read stdin so even a path with backslashes cannot escape the digest.
  if ! sum=$(sha256sum < "$2"); then
    printf '[bootstrap] ERROR: cannot calculate SHA-256 for %s\n' "$1" >&2
    return 1
  fi
  expected=$(printf '%s' "$3" | tr ABCDEF abcdef) || return 1
  if [ "${sum%% *}" != "$expected" ]; then
    printf '[bootstrap] ERROR: SHA-256 mismatch for %s\n' "$1" >&2
    rm -f -- "$2"
    return 1
  fi
)

# GitHub downloads: try each proxy prefix in GH_PROXY (space-separated, "" =
# direct), abandoning any source that stalls under 50 KB/s for 30 s. Measured
# from a China host 2026-10: gh-proxy.com ~2 MB/s, ghfast.top stalls after
# its redirect, direct github.com 0 B/s.
gh_fetch() { # url, private staging path
  for gh_prefix in $GH_PROXY ""; do
    [ "$gh_prefix" = _ ] && gh_prefix=""
    if curl -fL --retry 1 -C - --connect-timeout 15 --speed-limit 51200 --speed-time 30 -o "$2" "${gh_prefix}$1"; then
      return 0
    fi
    echo "  (source ${gh_prefix:-direct} failed, trying the next)"
  done
  return 1
}

install_cored() {
  if [ -n "${MYNAH_CORED_BIN:-}" ]; then
    if [ -z "${MYNAH_CORED_SHA256:-}" ]; then
      install -m 755 "$MYNAH_CORED_BIN" "$PREFIX/bin/cored"
      return
    fi
    # Only verify and publish the private copy, never delete the input file.
    cp -- "$MYNAH_CORED_BIN" "$download_dir/cored" || return 1
    verify_download cored "$download_dir/cored" "$MYNAH_CORED_SHA256" || return 1
    chmod 755 "$download_dir/cored" || return 1
  elif [ -x "$PREFIX/bin/cored" ]; then
    verify_download cored "$PREFIX/bin/cored" "${MYNAH_CORED_SHA256:-}"
    return
  elif gh_fetch "https://github.com/honwee/mynah/releases/download/$MYNAH_VERSION/cored-linux-amd64" "$download_dir/cored"; then
    verify_download cored "$download_dir/cored" "${MYNAH_CORED_SHA256:-}" || return 1
    chmod +x "$download_dir/cored" || return 1
  elif [ -n "${MYNAH_CORED_SHA256:-}" ]; then
    echo "[bootstrap] ERROR: could not download pinned cored $MYNAH_VERSION" >&2
    return 1
  elif command -v go >/dev/null && (cd "$SRC" && go build -o "$PREFIX/bin/cored" ./cmd/cored); then
    chmod +x "$PREFIX/bin/cored"
    return
  else
    echo "[bootstrap] ERROR: could not download cored $MYNAH_VERSION and no Go toolchain to build it" >&2
    return 1
  fi
  mv -- "$download_dir/cored" "$PREFIX/bin/cored"
}

install_presets() {
  gh_fetch "https://github.com/honwee/mynah/releases/download/$MYNAH_VERSION/mynah-presets-$MYNAH_VERSION.tar.gz" "$download_dir/mynah-presets.tgz" &&
    verify_download presets "$download_dir/mynah-presets.tgz" "${MYNAH_PRESETS_SHA256:-}" &&
    tar xzf "$download_dir/mynah-presets.tgz" -C "$PREFIX/presets" &&
    rm -f "$download_dir/mynah-presets.tgz"
}

install_miniconda() {
  curl -fL --retry 3 -o "$download_dir/mc.sh" https://mirrors.tuna.tsinghua.edu.cn/anaconda/miniconda/Miniconda3-py310_24.9.2-0-Linux-x86_64.sh &&
    verify_download Miniconda "$download_dir/mc.sh" "${MYNAH_MINICONDA_SHA256:-}" &&
    bash "$download_dir/mc.sh" -b -p "$CONDA_ROOT" &&
    rm -f "$download_dir/mc.sh"
}

install_ollama() {
  gh_fetch "https://github.com/ollama/ollama/releases/download/$OLLAMA_VERSION/ollama-linux-amd64.tar.zst" "$download_dir/ollama.tar.zst" &&
    verify_download Ollama "$download_dir/ollama.tar.zst" "${MYNAH_OLLAMA_SHA256:-}" &&
    mkdir -p "$PREFIX/ollama" &&
    tar --use-compress-program=unzstd -xf "$download_dir/ollama.tar.zst" -C "$PREFIX/ollama" &&
    rm -f "$download_dir/ollama.tar.zst"
}
