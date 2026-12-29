#!/usr/bin/env bash
# Run with bash deploy/setup/test-model-paths.sh. No Docker, GPU or downloads.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
mkdir -p deploy/{compose,setup} bin
cp "$here"/{avatar,wav2lipls}.sh deploy/setup/
cp "$here"/../compose/{model-env,setup-flashhead}.sh deploy/compose/
env_file=deploy/compose/.env
export PATH="$PWD/bin:$PATH" trace="$PWD/trace"
unset PL_MODELS_DIR AVATAR_DIR WAV2LIPLS_HUBERT_DIR WAV2LIPLS_CKPT FACE_SIZE \
  WAV2LIPLS_CKPT_URL DEFAULT_AVATAR_URL HF_ENDPOINT FLASHHEAD_DIR FLASHHEAD_REPO \
  FLASHHEAD_PORT AVATAR_PORT GPU AVATAR_GPU FLASHHEAD_GPU

# Use separate processes to observe only what setup actually exports.
cat > bin/git <<'MOCK'
#!/usr/bin/env bash
echo "clone ${!#}" >> "$trace"
MOCK
cat > bin/docker <<'MOCK'
#!/usr/bin/env bash
set -eu
if [[ $1 == compose ]]; then
  [[ $PWD == "${trace%/*}/deploy/compose" ]]
  case "${!#}" in
    avatar)
      echo "avatar ${PL_MODELS_DIR:-}|${FACE_SIZE:-}|${AVATAR_PORT:-}|$AVATAR_GPU"
      echo "paths ${WAV2LIPLS_CKPT:-}|${AVATAR_DIR:-}|${WAV2LIPLS_HUBERT_DIR:-}"
      ;;
    flashhead)
      echo "flashhead ${FLASHHEAD_DIR:-}|${FLASHHEAD_PORT:-}|$FLASHHEAD_GPU"
      ;;
    *) exit 1 ;;
  esac >> "$trace"
  exit 42  # stop before the readiness loop
fi
[[ $1 == run ]]
shift
while [[ $1 != -v ]]; do
  case $1 in
    DEST=*) dest=${1#*=} ;;
    URL=*) url=${1#*=} ;;
    HF_ENDPOINT=*) url=${1#*=} ;;
  esac
  shift
done
echo "download ${dest:-/fh}|$2|$url" >> "$trace"
MOCK
chmod +x bin/{git,docker}

# Port zero keeps the initial loopback probe from finding a running worker.
run_setup() {
  local script=$1 status=0
  shift
  : > "$trace"
  bash "deploy/setup/$script.sh" "$@" >log 2>&1 || status=$?
  if [[ $status != 42 ]]; then
    cat log >&2
    echo "expected $script to reach docker compose, exit status $status" >&2
    exit 1
  fi
}

# No flag: ignore wav2lipLS settings in .env and retain checkout-local defaults.
printf 'PL_MODELS_DIR=/wrong\nAVATAR_DIR=/wrong\nFACE_SIZE=384\nAVATAR_GPU=7\n' > "$env_file"
AVATAR_PORT=0 DEFAULT_AVATAR_URL=standalone run_setup wav2lipls
root="$PWD/.data/models"
public=https://github.com/honwee/mynah/releases/download/v0.1.0/wav2lipls-256.pth
diff -u - "$trace" <<EXPECTED
download $root/wav2lipls/wav2lipls-256.pth|$root:$root|$public
download $root/avatars/personalive-default|$root:$root|standalone
download $root/hubert-large-ls960-ft|$root:$root|https://hf-mirror.com
avatar ||0|2
paths ||
EXPECTED

# Quotes, comments, duplicates, CRLF and no final newline. A blank shell
# variable lets .env supply the value. Treat even allowed values as data.
root="$PWD/models #1"
ckpt="$root/weights/384=full.pth"
bake="$root/"'$(touch executed)'
hubert="$root/audio/encoder"
printf '%s\r\n' 'PL_MODELS_DIR=/wrong' " PL_MODELS_DIR = '$root'  # root" \
  "WAV2LIPLS_CKPT=\"$ckpt\"" "AVATAR_DIR='$bake'" "WAV2LIPLS_HUBERT_DIR='$hubert'" \
  'FACE_SIZE=384' 'WAV2LIPLS_CKPT_URL=https://host/a?x=y#v2 # note' \
  'HF_ENDPOINT=https://mirror' 'AVATAR_GPU=4' 'AVATAR_PORT=0' \
  'GPU=8' 'PATH=/ignored' 'touch executed' > "$env_file"
printf 'DEFAULT_AVATAR_URL="bake #2"  # note' >> "$env_file"
PL_MODELS_DIR= run_setup wav2lipls --compose
[[ ! -e executed ]]
diff -u - "$trace" <<EXPECTED
download $ckpt|$root:$root|https://host/a?x=y#v2
download $bake|$root:$root|bake #2
download $hubert|$root:$root|https://mirror
avatar $root|384|0|4
paths $ckpt|$bake|$hubert
EXPECTED

# Shell root and URL win. Last empty assignments restore derived defaults.
printf '\n%s\n' 'WAV2LIPLS_CKPT=""' 'AVATAR_DIR= # default' 'WAV2LIPLS_HUBERT_DIR=' \
  'FACE_SIZE=' 'WAV2LIPLS_CKPT_URL=' >> "$env_file"
root="$PWD/shell models"
PL_MODELS_DIR="$root" DEFAULT_AVATAR_URL=shell GPU=0 run_setup wav2lipls --compose
diff -u - "$trace" <<EXPECTED
download $root/wav2lipls/wav2lipls-256.pth|$root:$root|$public
download $root/avatars/personalive-default|$root:$root|shell
download $root/hubert-large-ls960-ft|$root:$root|https://mirror
avatar $root|256|0|0
paths $root/wav2lipls/wav2lipls-256.pth|$root/avatars/personalive-default|$root/hubert-large-ls960-ft
EXPECTED

# Fail before downloading to an empty root or a path the worker cannot see.
for setting in 'PL_MODELS_DIR=' 'PL_MODELS_DIR=/./' 'AVATAR_DIR=/models-other/face' 'WAV2LIPLS_CKPT=/models/../other'; do
  printf 'PL_MODELS_DIR=/models\n%s\n' "$setting" > "$env_file"
  : > "$trace"
  if bash deploy/setup/wav2lipls.sh --compose >log 2>&1; then exit 1; fi
  grep -q PL_MODELS_DIR log
  [[ ! -s $trace ]]
done

# FlashHead provisions in a child shell. The parent must export the same
# directory to Compose, while the unflagged launcher keeps its prior behavior.
root="$PWD/FlashHead #2"
printf '%s\n' "FLASHHEAD_DIR='$root' # comment" 'FLASHHEAD_PORT=0' \
  'HF_ENDPOINT=https://mirror' 'FLASHHEAD_GPU=3' > "$env_file"
FLASHHEAD_PORT=0 run_setup avatar
diff -u - "$trace" <<EXPECTED
clone $root
download /fh|$root:/fh|https://hf-mirror.com
flashhead |0|2
EXPECTED
run_setup avatar --compose
diff -u - "$trace" <<EXPECTED
clone $root
download /fh|$root:/fh|https://mirror
flashhead $root|0|3
EXPECTED
root="$PWD/shell #3"
FLASHHEAD_DIR="$root" GPU=1 run_setup avatar --compose
diff -u - "$trace" <<EXPECTED
clone $root
download /fh|$root:/fh|https://mirror
flashhead $root|0|1
EXPECTED
echo 'Setup model path tests passed'
