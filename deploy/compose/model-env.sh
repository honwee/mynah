#!/usr/bin/env bash
# Shared by the avatar installers. Read only the keys named by the caller.
# This is a literal, single-line subset of Compose .env, never shell code.
read_model_env() {
  local file="$1" key line value keys=" "
  shift
  [[ -f $file ]] || return 0

  # Snapshot nonempty shell overrides before parsing so later assignments in
  # the file (including a final empty value) can replace earlier ones.
  for key in "$@"; do
    if [[ -z ${!key:-} ]]; then keys+="$key "; fi
  done
  [[ $keys != " " ]] || return 0
  while IFS= read -r line || [[ -n $line ]]; do
    [[ $line =~ ^[[:space:]]*([A-Za-z_][A-Za-z0-9_]*)[[:space:]]*= ]] || continue
    key="${BASH_REMATCH[1]}"
    [[ $keys == *" $key "* ]] || continue
    value="${line#*=}"
    if [[ $value =~ ^[[:space:]]*\"([^\"]*)\"([[:space:]]+#.*)?[[:space:]]*$ ||
          $value =~ ^[[:space:]]*\'([^\']*)\'([[:space:]]+#.*)?[[:space:]]*$ ]]; then
      value="${BASH_REMATCH[1]}"
    else
      value="$(sed -E 's/[[:space:]]+#.*//; s/^[[:space:]]+|[[:space:]]+$//g' <<< "$value")"
    fi
    printf -v "$key" '%s' "$value"
  done < "$file"
}

# The dev stack bind-mounts each required root at the same absolute path.
# An empty root would fail Compose interpolation after a potentially large download.
load_compose_model_env() {
  local file="$1/.env" engine="$2" root path
  shift 2
  if [[ $# != 1 || $1 != --compose ]]; then
    echo "Usage: bash $0 [--compose]" >&2
    return 2
  fi
  case "$engine" in
    flashhead)
      read_model_env "$file" FLASHHEAD_DIR FLASHHEAD_PORT FLASHHEAD_GPU AVATAR_GPU HF_ENDPOINT
      root=FLASHHEAD_DIR
      export FLASHHEAD_DIR FLASHHEAD_PORT
      ;;
    wav2lipls)
      read_model_env "$file" PL_MODELS_DIR WAV2LIPLS_CKPT AVATAR_DIR WAV2LIPLS_HUBERT_DIR \
        FACE_SIZE WAV2LIPLS_CKPT_URL DEFAULT_AVATAR_URL AVATAR_PORT AVATAR_GPU HF_ENDPOINT
      root=PL_MODELS_DIR
      export PL_MODELS_DIR AVATAR_PORT
      ;;
  esac
  path="${!root:-}"
  # Reject volume separators, traversal and aliases of / before any writes.
  if [[ $path != /* || $path == *:* || $path/ == */../* || $path -ef / ]]; then
    echo "Set $root to an absolute model directory in the shell or $file (avoid the filesystem root, .. segments and colons)." >&2
    return 1
  fi
}
