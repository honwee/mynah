#!/usr/bin/env bash
# Run with bash deploy/compose/test-setup-flashhead.sh. No network or GPU needed.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/deploy/compose"
cp "$here/setup-flashhead.sh" "$here/model-env.sh" "$tmp/deploy/compose/"
cd "$tmp"
env_file=deploy/compose/.env
default="$PWD/.data/SoulX-FlashHead"

# Capture the two paths passed to external tools without provisioning anything.
git() { printf '%s\n' "${!#}" > clone-path; }
docker() {
  while [[ $1 != -v ]]; do shift; done
  printf '%s\n' "$2" > mount-path
}
export -f git docker

check_target() {
  local expected="$1"
  : > clone-path
  : > mount-path
  FLASHHEAD_DIR="${2:-}" bash deploy/compose/setup-flashhead.sh "${@:3}" >/dev/null
  if [[ $(<clone-path) != "$expected" || $(<mount-path) != "$expected:/fh" ]]; then
    printf 'expected %q, got clone %q and mount %q\n' "$expected" "$(<clone-path)" "$(<mount-path)" >&2
    exit 1
  fi
}

# Keep the shipped assignment and comment, redirecting /srv into the sandbox.
sed "s|^FLASHHEAD_DIR=|&$PWD|" "$here/.env.example" > "$env_file"
check_target "$PWD/srv/mynah/SoulX-FlashHead"
printf 'FLASHHEAD_DIR=  "my models #1"   # note\n' > "$env_file"
check_target 'my models #1'
printf "FLASHHEAD_DIR=' my models #2 '  # note\n" > "$env_file"
check_target ' my models #2 '
printf 'FLASHHEAD_DIR=  models#v1=full \t # note\r\n' > "$env_file"
check_target 'models#v1=full'
printf 'FLASHHEAD_DIR=#models\n' > "$env_file"
check_target '#models'
printf 'FLASHHEAD_DIR="$(echo literal)"\n' > "$env_file"
check_target '$(echo literal)'
printf 'FLASHHEAD_DIR=\n' > "$env_file"
check_target "$default"
printf 'FLASHHEAD_DIR=  # use default\n' > "$env_file"
check_target "$default"
printf 'FLASHHEAD_DIR=first\nFLASHHEAD_DIR=  last  \n' > "$env_file"
check_target last
check_target 'override #3' 'override #3'
printf 'FLASHHEAD_DIR=first\nFLASHHEAD_DIR=' > "$env_file"
check_target "$default"

# --compose requires an absolute bind source. No fallback download on bad config.
for value in '' relative // /./ /missing/.. /models:/other; do
  printf 'FLASHHEAD_DIR=/ignored\r\nFLASHHEAD_DIR=%s' "$value" > "$env_file"
  : > clone-path
  if FLASHHEAD_DIR= bash deploy/compose/setup-flashhead.sh --compose >log 2>&1; then
    echo "expected failure for FLASHHEAD_DIR=$value" >&2
    exit 1
  fi
  grep -q FLASHHEAD_DIR log
  [[ ! -s clone-path ]]
done
printf 'FLASHHEAD_DIR=/first\r\n FLASHHEAD_DIR = "%s/my models #1" # note\r\n' "$PWD" > "$env_file"
check_target "$PWD/my models #1" '' --compose
check_target "$PWD/override #3" "$PWD/override #3" --compose
printf 'FLASHHEAD_DIR=%s/$(touch executed)\nPATH=/ignored\ntouch executed\n' "$PWD" > "$env_file"
check_target "$PWD/"'$(touch executed)' '' --compose
[[ ! -e executed ]]
echo 'FlashHead directory tests passed'
