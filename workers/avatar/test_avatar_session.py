"""CPU-only avatar session regressions. Only NumPy and the stdlib are needed."""
import importlib.util
import os
import sys
import threading
import time
import unittest
from contextlib import ExitStack
from pathlib import Path
from queue import Queue
from tempfile import TemporaryDirectory
from types import SimpleNamespace
from unittest.mock import Mock, mock_open, patch

import numpy as np


class Frame(SimpleNamespace):
    def WhichOneof(self, name):
        return next(iter(vars(self)))


def load_worker(name):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(name + ".py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


# Exercise the actual Session generators, including their request threads.
# Stub the model, gRPC messages and codecs without changing other tests' imports.
pb = SimpleNamespace(ServerFrame=Frame, Ready=SimpleNamespace, EngineError=SimpleNamespace,
                     VideoFrame=SimpleNamespace, AudioFrame=SimpleNamespace, Stats=SimpleNamespace)
stubs = {
    "avatarengine.v1": SimpleNamespace(avatarengine_pb2=pb,
                                      avatarengine_pb2_grpc=SimpleNamespace(AvatarEngineServicer=object)),
    "grpc": Mock(), "av": Mock(), "cv2": Mock(),
    "torch": SimpleNamespace(inference_mode=lambda: lambda fn: fn, load=Mock()),
    "flash_head.inference": Mock(), "flashhead_engine": Mock(),
}
with patch.dict(sys.modules, stubs), patch.object(sys, "path", sys.path.copy()), \
        patch.dict(os.environ, FLASHHEAD_DIR=os.getcwd()), patch("logging.basicConfig"):
    common = load_worker("avatar_common")
    sys.modules["avatar_common"] = common
    flash = load_worker("server")
    muse = load_worker("musetalk_engine")


class Encoder:
    def __init__(self, *args):
        pass

    def encode(self, data, **kwargs):
        return [data.tobytes()]

    def close(self):
        pass


class FlashEngine:
    chunk_samples, slice_len = 640, 1

    def __init__(self, path):
        self.path = path
        self.loads = []

    def load_avatar(self, path, use_face_crop):
        self.path = path  # The real engine can mutate before it raises.
        self.loads.append(path)
        if path.endswith("corrupt"):
            raise ValueError("corrupt portrait")

    def warmup(self, n_chunks):
        if self.path.endswith("warmup"):
            raise RuntimeError("warmup failed")

    def start_session(self, sid, av_chunks):
        if self.path.endswith("start"):
            raise RuntimeError("reapplying portrait failed")
        self.pcm = None

    def push_audio(self, pcm):
        self.pcm = pcm

    def read_video_frame(self, timeout):
        if self.pcm is None:
            return None
        pcm, self.pcm = self.pcm, None
        return 0, 0, np.array([Path(self.path).name.encode()]), pcm

    def close_session(self):
        pass


def muse_engine():
    # Skip model construction. Run the real silence pipeline and bake loader.
    engine = muse.MuseTalkEngine.__new__(muse.MuseTalkEngine)
    engine.H, engine.W = 4, 4
    engine.infer_silence = False
    engine.chunk_samples, engine.slice_len, engine.batch_size = 640, 1, 1
    engine.device = "cpu"
    engine.unet = Mock()
    engine.default_avatar = "A"
    engine.avatars = {"A": dict(frames=[np.full((4, 4, 3), ord("A"), np.uint8)],
                                coords=[], masks=[], mask_coords=[], latents=[])}
    engine._preloaded, engine._lru, engine.max_avatars = {"A"}, ["A"], 2
    engine._activate("A")
    engine._quit = threading.Event()
    engine._in_q, engine._feat_q, engine._paste_q, engine._out_q = Queue(), Queue(), Queue(), Queue()
    engine._feat_thread = engine._gpu_thread = engine._paste_thread = None
    return engine


class AvatarSessionTest(unittest.TestCase):
    dims = (4, 4, 25, 16000)

    def setUp(self):
        stack = ExitStack()
        self.addCleanup(stack.close)
        self.enter = stack.enter_context
        self.root = Path(self.enter(TemporaryDirectory()))
        for module in (common, flash):
            self.enter(patch.multiple(module, VP8StreamEncoder=Encoder, OpusStreamEncoder=Encoder))

    def session(self, service, avatar, avatar_id=""):
        stop = threading.Event()

        def requests():
            yield Frame(start=SimpleNamespace(session_id="test", avatar_id=avatar_id,
                                              cond_image=avatar, video_codec="", idle_local=False))
            stop.wait(3)  # A rejected session must not wait for Close or EOF.
            yield Frame(close=True)

        frames = []
        try:
            for frame in service.Session(requests(), None):
                frames.append(frame)
                if hasattr(frame, "video"):
                    stop.set()
        finally:
            stop.set()
        self.assertFalse(service._lock.locked())
        return frames

    def assert_rejected(self, service, avatar, avatar_id=""):
        started = time.monotonic()
        with self.assertLogs("avatar-worker", level="WARNING"):
            frames = self.session(service, avatar, avatar_id)
        self.assertLess(time.monotonic() - started, 2)
        self.assertEqual([f.WhichOneof("msg") for f in frames], ["error"])
        self.assertNotIn("no SessionSpec", frames[0].error.message)
        return frames[0].error.message

    def assert_face(self, service, avatar, expected, avatar_id=""):
        frames = self.session(service, avatar, avatar_id)
        self.assertEqual(frames[0].WhichOneof("msg"), "ready")
        videos = [f.video.data for f in frames if hasattr(f, "video")]
        self.assertTrue(videos)
        self.assertEqual(set(videos), {expected})

    def test_flashhead_failed_switch_and_recovery(self):
        a, c = str(self.root / "A"), str(self.root / "C")
        Path(a).touch()
        Path(c).touch()
        for failure in ("missing", "corrupt", "warmup", "start"):
            with self.subTest(failure=failure):
                b = self.root / failure
                if failure != "missing":
                    b.touch()
                service = flash.AvatarEngineServicer(FlashEngine(a), self.dims, [], avatar_path=a)
                self.assert_face(service, a, b"A")
                self.assertIn(failure if failure != "start" else "reapplying",
                              self.assert_rejected(service, str(b)))
                self.assertIsNone(service.loaded_avatar)
                self.assertIsNone(service.body_bgr)
                self.assertEqual((service.W, service.H), self.dims[:2])
                self.assert_face(service, c, b"C")

    def test_flashhead_halfbody_failure_clears_canvas_and_boot_idle(self):
        a, b, c = (str(self.root / name) for name in ("A.halfbody.png", "B.halfbody.png", "C"))
        for path in (a, b, c):
            Path(path).touch()
        blend = dict(face_box=[0, 0, 4, 4], crop_box=[0, 0, 4, 4], mask=np.ones((4, 4)))
        halfbody = Mock()
        halfbody.load_blend.side_effect = [blend, dict(blend, mask=np.ones((2, 2)))]
        self.enter(patch.dict(sys.modules, halfbody=halfbody))
        self.enter(patch.object(flash.cv2, "imread", return_value=np.zeros((8, 6, 3))))
        service = flash.AvatarEngineServicer(
            FlashEngine(a), self.dims, [np.array(b"A")], avatar_path=a,
            halfbody_png=a, blend_path="A.blend.npz", face_dims=(4, 4))
        self.assert_face(service, a, b"A")
        self.assertIn("blend", self.assert_rejected(service, b))
        self.assertIsNone(service.loaded_avatar)
        self.assertIsNone(service.body_bgr)
        self.assertIsNone(service._blend)
        self.assertEqual((service.W, service.H), (4, 4))
        self.assert_face(service, c, b"C")

    def test_flashhead_failed_warmup_invalidates_cache(self):
        a, b = str(self.root / "A"), str(self.root / "warmup")
        Path(a).touch()
        Path(b).touch()
        service = flash.AvatarEngineServicer(FlashEngine(a), self.dims, [], avatar_path=a)
        self.assert_rejected(service, b)
        self.assert_face(service, "", b"A")
        self.assertEqual(service.engine.loads, [b, a])
        self.assert_face(service, " ", b"A")
        self.assertEqual(service.engine.loads, [b, a])

    def test_musetalk_failed_bakes_and_recovery(self):
        engine = muse_engine()
        service = common.AvatarSessionServicer(engine, self.dims)
        self.enter(patch.object(muse, "open", mock_open(), create=True))
        self.enter(patch.object(muse.pickle, "load", return_value=[(0, 0, 4, 4)]))
        self.enter(patch.object(muse, "_sorted_imgs", side_effect=lambda directory: [directory]))
        self.enter(patch.object(muse.cv2, "cvtColor", side_effect=lambda img, code: img))
        latent = Mock(shape=(1, 8, 32, 32))
        self.enter(patch.object(muse.torch, "load", return_value=[latent]))

        def decode(path):
            if path.endswith("corrupt/mask"):
                return None
            h = 6 if path.endswith("wrong-size/full_imgs") else 4
            return np.full((h, 4, 3), ord("C"), np.uint8)

        self.enter(patch.object(muse.cv2, "imread", side_effect=decode))
        self.assert_face(service, "A", b"A" * 48)
        for failure, reason in (("missing", "missing"), ("corrupt", "decode"), ("wrong-size", "frame size")):
            with self.subTest(failure=failure):
                b = self.root / failure
                if failure != "missing":
                    b.mkdir()
                self.assertIn(reason, self.assert_rejected(service, str(b)))
                self.assertEqual(engine._lru, ["A"])
                self.assertNotIn(str(b), engine.avatars)
                self.assertEqual(engine.active_avatar, "A")
        c = self.root / "C"
        c.mkdir()
        self.assert_face(service, str(c), b"C" * 48)
        # A failed tensor transfer must not evict C from the now-full cache.
        latent.to.side_effect = TypeError("bad latent")
        self.assertIn("bad latent", self.assert_rejected(service, str(self.root)))
        self.assertEqual(engine._lru, ["A", str(c)])
        self.assertIn(str(c), engine.avatars)
        self.assert_face(service, "", b"C" * 48)
        self.assert_face(service, "", b"A" * 48, "default")
        self.assert_face(service, "/assets/mynah-default.jpg", b"A" * 48, "default")

    def test_type_error_does_not_retry_without_avatar(self):
        engine = FlashEngine("A")
        engine.start_session = Mock(side_effect=TypeError("bad latent"))
        service = common.AvatarSessionServicer(engine, self.dims)
        self.assertIn("bad latent", self.assert_rejected(service, "B"))
        engine.start_session.assert_called_once_with("test", av_chunks=True, avatar="B")

    def test_single_avatar_engine_and_unresolved_id(self):
        engine = FlashEngine("A")  # Same start_session signature as wav2lipLS.
        service = common.AvatarSessionServicer(engine, self.dims)
        self.assert_rejected(service, "  ", "bake:unknown")
        self.assert_face(service, "/bakes/A", b"A", "bake:A")
        self.assert_face(service, "", b"A", "default")


if __name__ == "__main__":
    unittest.main()
