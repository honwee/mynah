#!/usr/bin/env python
"""Mynah AvatarEngine gRPC worker — Wav2LipLS (high-quality) backend.

Drop-in alternative to server.py / wav2lip_server.py: same
proto/avatarengine/v1 contract, model-agnostic pump from avatar_common.
The checkpoint determines the model size. The v0.1.0 public asset uses 192px
face crops, including when selected with --face-size 256.

Model assets (checkpoint + baked avatar dir) are NOT vendored — they are fetched
by deploy/setup/wav2lipls.sh into $PL_MODELS_DIR and passed here via --ckpt /
--avatar-dir (or the WAV2LIPLS_CKPT / AVATAR_DIR env vars). No private paths are
baked into this file.

Launch (see run_wav2lipls_worker.sh):
  CUDA_VISIBLE_DEVICES=2 PERSONALIVE_GEN=<repo>/gen/python \
    python wav2lipls_server.py --port 9414 --face-size 384 \
      --ckpt $PL_MODELS_DIR/wav2lipls/wav2lipls-384.pth \
      --avatar-dir $PL_MODELS_DIR/avatars/personalive-default
"""
import argparse
import logging
import os
import sys
from concurrent import futures

import grpc

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
log = logging.getLogger("avatar-worker")

HERE = os.path.dirname(os.path.abspath(__file__))
GEN = os.environ.get("PERSONALIVE_GEN", os.path.join(HERE, "..", "..", "gen", "python"))
for p in (HERE, GEN, os.path.dirname(HERE)):
    if p not in sys.path:
        sys.path.insert(0, p)

from avatarengine.v1 import avatarengine_pb2_grpc as pbg   # noqa: E402
from avatar_common import AvatarSessionServicer            # noqa: E402
from wav2lipls_engine import Wav2LipLSEngine               # noqa: E402
import worker_bind                                         # noqa: E402

LTPRO = ""  # no private path baked in; assets come from env/flags (see deploy/setup/wav2lipls.sh)
# Per-size fallbacks when neither --ckpt nor WAV2LIPLS_CKPT is set.
CKPT = {192: os.environ.get("WAV2LIPLS_CKPT_192", ""),
        256: os.environ.get("WAV2LIPLS_CKPT_256", ""),
        384: os.environ.get("WAV2LIPLS_CKPT_384", "")}


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, default=9414)
    ap.add_argument("--face-size", type=int, default=384, choices=CKPT.keys(),
                    help="requested size and checkpoint selector (standalone default: 384). "
                         "Weights determine the effective size. The public v0.1.0 256 asset "
                         "uses 192px faces and accepts 192px or 256px bakes.")
    ap.add_argument("--ckpt", default=os.environ.get("WAV2LIPLS_CKPT", ""),
                    help="LS checkpoint (.pth); else $WAV2LIPLS_CKPT / $WAV2LIPLS_CKPT_<size>")
    ap.add_argument("--avatar-dir", default=os.environ.get("AVATAR_DIR", ""),
                    help="baked avatar dir (full_imgs/face_imgs/coords.pkl); else $AVATAR_DIR")
    ap.add_argument("--hubert-dir", default=os.environ.get("WAV2LIPLS_HUBERT_DIR", ""),
                    help="HuBERT feature extractor dir; else $WAV2LIPLS_HUBERT_DIR")
    ap.add_argument("--batch-size", type=int, default=16)
    ap.add_argument("--infer-silence", action="store_true",
                    help="run the model on silent chunks instead of emitting raw base "
                         "frames (required for articulated-mouth bakes)")
    ap.add_argument("--device", default=None)
    ap.add_argument("--h264-codec", default=os.environ.get("PERSONALIVE_H264", "libx264"))
    ap.add_argument("--preroll", type=int, default=int(os.environ.get("PERSONALIVE_PREROLL", "3")))
    args = ap.parse_args()
    host = worker_bind.bind_host()

    ckpt = args.ckpt or CKPT.get(args.face_size)
    if not ckpt or not os.path.exists(ckpt):
        raise SystemExit(
            f"wav2lipLS checkpoint not found for face_size={args.face_size}: {ckpt!r}\n"
            f"  run deploy/setup/wav2lipls.sh to fetch it, or pass "
            f"--ckpt / set $WAV2LIPLS_CKPT.")
    if not args.avatar_dir or not os.path.isdir(args.avatar_dir):
        raise SystemExit(
            f"avatar dir not found: {args.avatar_dir!r}\n"
            f"  pass --avatar-dir / set $AVATAR_DIR to a baked avatar, or export "
            f"DEFAULT_AVATAR_URL and run deploy/setup/wav2lipls.sh.")

    log.info("loading Wav2LipLSEngine (face_size=%d) ...", args.face_size)
    engine = Wav2LipLSEngine(args.avatar_dir, ckpt, args.face_size,
                             hubert_dir=args.hubert_dir or None, batch_size=args.batch_size,
                             device=args.device, infer_silence=args.infer_silence)
    engine.warmup(n_chunks=2)
    dims = (engine.width, engine.height, engine.fps, engine.SR)
    log.info("dims w=%d h=%d fps=%d sr=%d chunk_samples=%d slice_len=%d face_size=%d",
             *dims, engine.chunk_samples, engine.slice_len, engine.face_size)

    opts = [("grpc.max_send_message_length", 16 * 1024 * 1024),
            ("grpc.max_receive_message_length", 16 * 1024 * 1024)]
    server = grpc.server(futures.ThreadPoolExecutor(max_workers=4), options=opts)
    pbg.add_AvatarEngineServicer_to_server(
        AvatarSessionServicer(engine, dims, idle_frames=None, preroll=args.preroll,
                              h264_codec=args.h264_codec,
                              health_detail=f"wav2lipLS avatar engine (face_size={engine.face_size})"), server)
    worker_bind.start_grpc(server, host, args.port, log, "AvatarEngine (wav2lipLS) gRPC worker")
    server.wait_for_termination()


if __name__ == "__main__":
    main()
