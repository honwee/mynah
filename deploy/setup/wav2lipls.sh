#!/usr/bin/env bash
# Mynah setup · wav2lipLS (light/low-VRAM avatar engine, opt-in).
# Fetches the three assets wav2lipLS needs into $PL_MODELS_DIR (bind-mounted into
# the worker at the same path), then builds + starts the worker:
#   1. wav2lipLS checkpoint   ($WAV2LIPLS_CKPT_URL  -> wav2lipls/wav2lipls-<size>.pth)
#   2. default baked avatar   ($DEFAULT_AVATAR_URL  -> avatars/personalive-default/)
#   3. HuBERT feature model   (facebook/hubert-large-ls960-ft, via HF mirror)
# All idempotent + mirror-aware (China-friendly). Host needs only docker.
# Pass --compose to read model settings from deploy/compose/.env.
set -euo pipefail
SETUP_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
COMPOSE_DIR="$SETUP_DIR/../compose"
if (( $# )); then
  source "$COMPOSE_DIR/model-env.sh"
  load_compose_model_env "$COMPOSE_DIR" wav2lipls "$@"
fi
AVATAR_PORT="${AVATAR_PORT:-9420}"
FACE_SIZE="${FACE_SIZE:-256}"
# 256 selects the public filename (v0.1.0 runs at 192px). 384 is handed out in the community
# group / on request (mynah@au56.com) — set WAV2LIPLS_CKPT_URL or drop the .pth in place.
if [ -z "${WAV2LIPLS_CKPT_URL:-}" ] && [ "$FACE_SIZE" = "256" ]; then
  WAV2LIPLS_CKPT_URL="https://github.com/honwee/mynah/releases/download/v0.1.0/wav2lipls-256.pth"
fi
export HF_ENDPOINT="${HF_ENDPOINT:-https://hf-mirror.com}"   # China-friendly HF mirror

PL_MODELS_DIR="${PL_MODELS_DIR:-$(cd "$(dirname "$0")/../.." && pwd)/.data/models}"
CKPT="${WAV2LIPLS_CKPT:-$PL_MODELS_DIR/wav2lipls/wav2lipls-$FACE_SIZE.pth}"
AVATAR_DIR="${AVATAR_DIR:-$PL_MODELS_DIR/avatars/personalive-default}"
HUBERT_DIR="${WAV2LIPLS_HUBERT_DIR:-$PL_MODELS_DIR/hubert-large-ls960-ft}"

if (( $# )); then
  # Only PL_MODELS_DIR is visible to both the downloader and the worker.
  for dest in "$CKPT" "$AVATAR_DIR" "$HUBERT_DIR"; do
    if [[ $dest != "${PL_MODELS_DIR%/}/"* || /$dest/ == */../* ]]; then
      echo "Model path must be under PL_MODELS_DIR ($PL_MODELS_DIR): $dest" >&2
      exit 1
    fi
  done
  export WAV2LIPLS_CKPT="$CKPT" AVATAR_DIR WAV2LIPLS_HUBERT_DIR="$HUBERT_DIR" FACE_SIZE
  hubert_mount="$PL_MODELS_DIR"
else
  hubert_mount="$(dirname "$HUBERT_DIR")"
fi

if (exec 3<>/dev/tcp/127.0.0.1/"$AVATAR_PORT") 2>/dev/null; then
  echo "[avatar] 已在 :$AVATAR_PORT 运行 — 跳过"; exit 0
fi

# Fetch a plain URL (tarball or file) into a target. Resumable. Containerized so
# the host needs no curl/python. Tarballs (.tar.gz/.tgz) are unpacked into a dir.
fetch_url() {  # $1=url  $2=dest (file or dir)  $3=kind(file|tar)
  local url="$1" dest="$2" kind="$3"
  docker run --rm -e URL="$url" -e DEST="$dest" -e KIND="$kind" \
    -v "$PL_MODELS_DIR:$PL_MODELS_DIR" python:3.10-slim bash -c '
      set -e
      # The slim image does not include curl.
      apt-get update -qq
      apt-get install -y -qq --no-install-recommends curl
      if [ "$KIND" = tar ]; then
        mkdir -p "$DEST"
        echo "  下载并解包 -> $DEST"
        curl -fL --retry 3 -C - "$URL" -o /tmp/a.tgz
        tar -xzf /tmp/a.tgz -C "$DEST" --strip-components=0
      else
        mkdir -p "$(dirname "$DEST")"
        echo "  下载 -> $DEST"
        curl -fL --retry 3 -C - "$URL" -o "$DEST"
      fi'
}

# 1) wav2lipLS checkpoint
if [ -f "$CKPT" ]; then
  echo "[avatar] checkpoint 已就绪: $CKPT"
elif [ -n "${WAV2LIPLS_CKPT_URL:-}" ]; then
  echo "[avatar] 下载 wav2lipLS checkpoint ..."
  fetch_url "$WAV2LIPLS_CKPT_URL" "$CKPT" file
else
  echo "[avatar] ✗ 缺少 checkpoint 且未配置 WAV2LIPLS_CKPT_URL。"
  echo "         导出 WAV2LIPLS_CKPT_URL（--compose 也读取 deploy/compose/.env），或把 .pth 放到 $CKPT"
  echo "         256 版权重公开在 GitHub Release；384 版在社区群发放，或邮件 mynah@au56.com 索取。"
  exit 1
fi

# 2) default baked avatar (full_imgs/face_imgs/coords.pkl)
if [ -f "$AVATAR_DIR/coords.pkl" ]; then
  echo "[avatar] 默认形象已就绪: $AVATAR_DIR"
elif [ -n "${DEFAULT_AVATAR_URL:-}" ]; then
  echo "[avatar] 下载默认数字人形象 ..."
  fetch_url "$DEFAULT_AVATAR_URL" "$AVATAR_DIR" tar
else
  echo "[avatar] ✗ 缺少默认形象且未配置 DEFAULT_AVATAR_URL。"
  echo "         导出 DEFAULT_AVATAR_URL（--compose 也读取 deploy/compose/.env），或把已烘形象放到 $AVATAR_DIR"
  echo "         （需 full_imgs/ face_imgs/ coords.pkl）"
  exit 1
fi

# 3) HuBERT feature extractor (Apache-2.0) — via HF mirror
if [ -f "$HUBERT_DIR/config.json" ]; then
  echo "[avatar] HuBERT 已就绪"
else
  echo "[avatar] 下载 HuBERT 特征模型 (HF_ENDPOINT=$HF_ENDPOINT) ..."
  docker run --rm -e HF_ENDPOINT="$HF_ENDPOINT" -e REPO=facebook/hubert-large-ls960-ft -e DEST="$HUBERT_DIR" \
    -v "$hubert_mount:$hubert_mount" python:3.10-slim bash -c '
      pip install -q huggingface_hub
      python - <<PY
import os
from huggingface_hub import snapshot_download
snapshot_download(os.environ["REPO"], local_dir=os.environ["DEST"])
print("downloaded ->", os.environ["DEST"])
PY'
fi

echo "[avatar] 构建并启动 wav2lipLS 服务 ..."
cd "$COMPOSE_DIR"
export AVATAR_GPU="${GPU:-${AVATAR_GPU:-2}}"   # GPU picked in the wizard
echo "[avatar] GPU=$AVATAR_GPU"
docker compose --profile wav2lipls up -d --build avatar

echo "[avatar] 等待 :$AVATAR_PORT 就绪 ..."
for i in $(seq 1 90); do
  (exec 3<>/dev/tcp/127.0.0.1/"$AVATAR_PORT") 2>/dev/null && { echo "[avatar] READY"; exit 0; }
  sleep 2
done
echo "[avatar] 超时未就绪 — 查看: docker compose -f $COMPOSE_DIR/docker-compose.yml logs avatar"; exit 1
