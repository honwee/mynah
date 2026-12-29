#!/bin/sh
# Run with sh deploy/cloud/test-bootstrap-verify.sh. No network, root or GPU.
set -eu
here=$(CDPATH='' cd "$(dirname "$0")" && pwd)
# shellcheck source-path=SCRIPTDIR source=verify-downloads.sh
. "$here/verify-downloads.sh"
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' 0

cat > "$tmp/payload" <<'PAYLOAD'
#!/bin/sh
touch "$PREFIX/ran"
echo '-ice-tcp'
PAYLOAD
good=$(sha256sum < "$tmp/payload")
good=${good%% *}
upper=$(printf '%s' "$good" | tr abcdef ABCDEF)
wrong=$(printf '%064d' 0)

SRC=$tmp
GH_PROXY=
MYNAH_VERSION=v1
OLLAMA_VERSION=v1
CONDA_ROOT="$tmp/conda"
export PREFIX

new_case() {
  PREFIX="$tmp/test $1"
  mkdir -p "$PREFIX/bin" "$PREFIX/presets"
  unset MYNAH_CORED_SHA256 MYNAH_CORED_BIN MYNAH_PRESETS_SHA256 MYNAH_MINICONDA_SHA256 MYNAH_OLLAMA_SHA256
  response=ok
}

fail() {
  echo "FAIL: ${PREFIX##*/}: $*" >&2
  if [ -f "$PREFIX/log" ]; then cat "$PREFIX/log" >&2; fi
  exit 1
}

curl() {
  touch "$PREFIX/downloaded"
  while [ "$1" != -o ]; do shift; done
  case "$response" in
    ok|hash_error) cp "$tmp/payload" "$2" ;;
    partial) echo partial > "$2"; return 1 ;;
    interrupt)
      echo partial > "$2"
      # Signal the shell running the install, even inside a POSIX subshell
      # (where $$ would refer to the outer test runner).
      sh -c 'kill -TERM "$PPID"'
      return 1 ;;
  esac
}
sha256sum() {
  touch "$PREFIX/hashed"
  [ "$response" != hash_error ] || return 1
  command sha256sum
}
tar() { touch "$PREFIX/ran"; }
go() { touch "$PREFIX/built"; cp "$tmp/payload" "$3"; }

# Give each invocation its own bootstrap cleanup traps.
run_install() (
  validate_download_pins || exit 1
  start_downloads || exit 1
  case "$(stat -c %a "$download_dir")" in *700) ;; *) exit 1 ;; esac
  case "$1" in
    cored) install_cored && "$PREFIX/bin/cored" -h ;;
    presets) install_presets ;;
    Miniconda) install_miniconda ;;
    Ollama) install_ollama ;;
  esac
)

expect_success() {
  run_install "$1" > "$PREFIX/log" 2>&1 || fail "install failed"
  [ -f "$PREFIX/ran" ] || fail "did not execute or extract"
  for dir in "$PREFIX/bin"/.bootstrap.*; do
    [ ! -d "$dir" ] || fail "staging directory leaked"
  done
}

expect_failure() {
  if run_install "$1" > "$PREFIX/log" 2>&1; then fail "install succeeded"; else status=$?; fi
  if [ -n "$2" ]; then grep -Fq "$2" "$PREFIX/log" || fail "missing error: $2"; fi
  [ ! -e "$PREFIX/ran" ] || fail "executed or extracted unverified bytes"
  [ ! -e "$PREFIX/built" ] || fail "fell back to Go"
  [ -z "$(ls -A "$PREFIX/bin")" ] || fail "binary or staging directory left behind"
}

# Reject malformed pins even on skipped steps. Give the real bootstrap
# a PATH containing only dirname and a download marker.
mkdir "$tmp/preflight"
ln -s "$(command -v dirname)" "$tmp/preflight/dirname"
cat > "$tmp/preflight/curl" <<'CURL'
#!/bin/sh
: > "$PREFIX/downloaded"
CURL
chmod +x "$tmp/preflight/curl"
bash_path=$(command -v bash)
for artifact in cored presets Miniconda Ollama; do
  pin="MYNAH_$(printf '%s' "$artifact" | tr '[:lower:]' '[:upper:]')_SHA256"
  new_case "$artifact malformed"
  for malformed in short "${good}0" "g${good#?}"; do
    export "$pin=$malformed"
    if PATH="$tmp/preflight" "$bash_path" "$here/bootstrap.sh" --prefix "$PREFIX" --llm none > "$PREFIX/log" 2>&1; then
      fail "accepted malformed pin"
    fi
    grep -Fq "$pin must contain exactly 64 hexadecimal characters" "$PREFIX/log" || fail "late or missing validation"
    [ ! -e "$PREFIX/downloaded" ] || fail "downloaded before checking pins"
  done

  new_case "$artifact match"
  export "$pin=$upper"
  expect_success "$artifact"
  [ -f "$PREFIX/hashed" ] || fail "did not verify"
  if [ "$artifact" = cored ]; then cmp "$tmp/payload" "$PREFIX/bin/cored"; fi

  new_case "$artifact mismatch"
  export "$pin=$wrong"
  expect_failure "$artifact" "SHA-256 mismatch for $artifact"

  new_case "$artifact unset"
  expect_success "$artifact"
  [ ! -e "$PREFIX/hashed" ] || fail "hashed with no pin"

  new_case "$artifact empty"
  export "$pin="
  expect_success "$artifact"
  [ ! -e "$PREFIX/hashed" ] || fail "hashed with empty pin"
done

for source in cached local; do
  for result in match mismatch; do
    new_case "$source cored $result"
    if [ "$source" = cached ]; then
      install -m 755 "$tmp/payload" "$PREFIX/bin/cored"
    else
      MYNAH_CORED_BIN="$tmp/payload"
    fi
    if [ "$result" = match ]; then
      MYNAH_CORED_SHA256=$good
      expect_success cored
    else
      MYNAH_CORED_SHA256=$wrong
      expect_failure cored "SHA-256 mismatch for cored"
    fi
    [ ! -e "$PREFIX/downloaded" ] || fail "unexpected download"
    [ -f "$tmp/payload" ] || fail "removed local input"
  done
done

new_case "hash command failure"
response=hash_error
MYNAH_CORED_SHA256=$good
expect_failure cored "cannot calculate SHA-256 for cored"

new_case "pinned partial download"
response=partial
MYNAH_CORED_SHA256=$good
expect_failure cored "could not download pinned cored"

new_case "empty pin Go fallback"
response=partial
MYNAH_CORED_SHA256=
expect_success cored
[ -f "$PREFIX/built" ] || fail "lost unpinned fallback"
[ ! -e "$PREFIX/hashed" ] || fail "hashed with empty pin"

new_case "interrupted download"
response=interrupt
MYNAH_CORED_SHA256=$good
expect_failure cored ""
[ "$status" = 143 ] || fail "expected TERM exit, got $status"

echo "Bootstrap verification tests passed"
