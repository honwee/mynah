"""CPU-only avatar regressions. Only the optional checkpoint test needs model dependencies."""
import hashlib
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
                     PreloadReply=SimpleNamespace,
                     VideoFrame=SimpleNamespace, AudioFrame=SimpleNamespace, Stats=SimpleNamespace)
stubs = {
    "avatarengine.v1": SimpleNamespace(avatarengine_pb2=pb,
                                      avatarengine_pb2_grpc=SimpleNamespace(AvatarEngineServicer=object)),
    "grpc": Mock(), "av": Mock(), "cv2": Mock(), "tqdm": Mock(),
    "torch": SimpleNamespace(inference_mode=lambda: lambda fn: fn, load=Mock()),
    "flash_head.inference": Mock(), "flashhead_engine": Mock(),
}
with patch.dict(sys.modules, stubs), patch.object(sys, "path", [str(Path(__file__).parent), *sys.path]), \
        patch.dict(os.environ, FLASHHEAD_DIR=os.getcwd()), patch("logging.basicConfig"):
    common = load_worker("avatar_common")
    sys.modules["avatar_common"] = common
    flash = load_worker("server")
    muse = load_worker("musetalk_engine")
    bake = load_worker("bake_musetalk_avatar")
    ls = load_worker("wav2lipls_engine")


class Wav2LipLSTest(unittest.TestCase):
    @staticmethod
    def state(depth, channels):
        return {
            "audioBlocks.fc.0.weight": np.empty((channels, 40, 3)),
            "audioBlocks.fc.0.bias": np.empty(channels),
            **{f"face_encoder.down.{i}.0.conv.weight": np.empty(1) for i in range(depth)},
        }

    def test_checkpoint_sizes(self):
        for depth, channels, expected in [(6, 9, 192), (6, 16, 256), (7, 9, 384)]:
            with self.subTest(size=expected):
                state = self.state(depth, channels)
                self.assertEqual(ls._checkpoint_config(state)[1], expected)
                wrapped = {"state_dict": {"module._orig_mod." + k: v for k, v in state.items()}}
                normalized, size = ls._checkpoint_config(wrapped)
                self.assertEqual(size, expected)
                self.assertEqual(normalized.keys(), state.keys())

    def test_incompatible_checkpoints(self):
        state = self.state(6, 9)
        with self.assertRaisesRegex(ValueError, "state dict"):
            ls._checkpoint_config({"state_dict": {0: None}})
        with self.assertRaisesRegex(ValueError, "duplicate"):
            ls._checkpoint_config({**state, "module.audioBlocks.fc.0.bias": np.empty(9)})
        for bad in [{}, self.state(5, 9), self.state(7, 16), self.state(6, 12),
                    {**state, "audioBlocks.fc.0.bias": np.empty(16)},
                    {**state, "audioBlocks.fc.0.weight": np.empty((9, 40, 1))}]:
            with self.assertRaisesRegex(ValueError, "audioBlocks.fc.0"):
                ls._checkpoint_config(bad)

    def test_baked_face_sizes(self):
        engine = ls.Wav2LipLSEngine.__new__(ls.Wav2LipLSEngine)
        engine.face_size = 192
        small = np.zeros((192, 192, 3), np.uint8)
        large = np.zeros((256, 256, 3), np.uint8)
        with patch.object(ls, "open", mock_open(), create=True), \
                patch.object(ls.pickle, "load", return_value=[(), ()]), \
                patch.object(ls, "_read_imgs") as read, \
                patch.object(ls.cv2, "resize", return_value=small) as resize:
            read.side_effect = [[large] * 2, [large] * 2]
            with self.assertLogs("avatar-worker", level="WARNING"):
                engine.load_avatar("bake")
            self.assertEqual(resize.call_count, 2)
            resize.assert_called_with(large, (192, 192), interpolation=ls.cv2.INTER_AREA)
            self.assertIs(engine.face_list[0], small)
            self.assertIs(engine.frame_list[0], large)
            for faces in ([small, large], [small[:, :100]] * 2, [small[:96, :96]] * 2):
                read.side_effect = [[large] * 2, faces]
                with self.assertRaisesRegex(ValueError, "face_imgs"):
                    engine.load_avatar("bad")
                self.assertIs(engine.face_list[0], small)
            for face in (small, large, np.zeros((384, 384, 3), np.uint8)):
                engine.face_size = face.shape[0]
                read.side_effect = [[large] * 2, [face] * 2]
                engine.load_avatar("matching")
                self.assertIs(engine.face_list[0], face)

    def test_published_checkpoint(self):
        # Exercise the same strict loader as the worker, without HuBERT or a baked avatar.
        path = os.environ.get("WAV2LIPLS_TEST_CKPT", "")
        if not os.path.isfile(path):
            self.skipTest("set WAV2LIPLS_TEST_CKPT to the published wav2lipls-256.pth")
        digest = hashlib.sha256()
        with open(path, "rb") as f:
            for block in iter(lambda: f.read(1024 * 1024), b""):
                digest.update(block)
        self.assertEqual(digest.hexdigest(), "dcd016ae8c6d1f47ff3a104ee3220ccce30f1419cb10fed88a1cd981bdf3e6d4")
        import torch
        with patch.object(sys, "path", [str(Path(__file__).parent), *sys.path]):
            from wav2lipls_engine import _load_model
            with self.assertLogs("avatar-worker", level="WARNING") as logs:
                model = _load_model(path, requested_size=256)
        self.assertIn("face_size=192", logs.output[0])
        self.assertEqual(model.face_size, 192)
        audio = torch.zeros(1, 10, 1024)
        face = torch.zeros(1, 6, 192, 192)
        state = torch.zeros(2, 1, 512)
        with torch.inference_mode():
            start = time.perf_counter()
            out, hn, cn = model(audio, face, state, state)
            elapsed = time.perf_counter() - start
        self.assertEqual(out.shape, (1, 3, 192, 192))
        self.assertEqual(hn.shape, state.shape)
        self.assertEqual(cn.shape, state.shape)
        self.assertTrue(all(torch.isfinite(t).all() for t in (out, hn, cn)))
        print(f"strict load OK (256 -> 192), CPU forward {elapsed:.3f}s, "
              f"out={tuple(out.shape)}, hn={tuple(hn.shape)}, cn={tuple(cn.shape)}")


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
        self.enter(patch.dict(os.environ, MYNAH_MUSETALK_BAKE_ROOT=""))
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

    def trusted_bake(self):
        # Include glob metacharacters to ensure the checked directory is
        # exactly the one used to enumerate images.
        avatar = self.root / "bakes" / "[C]"
        for name in ("full_imgs", "mask"):
            directory = avatar / name
            directory.mkdir(parents=True)
            (directory / "0000.png").touch()
        for name in ("coords.pkl", "mask_coords.pkl", "latents.pt"):
            (avatar / name).touch()
        os.environ["MYNAH_MUSETALK_BAKE_ROOT"] = str(avatar.parent)
        return avatar

    def test_musetalk_rejects_outside_startup_directory_before_preloading(self):
        avatar = self.trusted_bake()
        for selection in (str(self.root), {"C": str(avatar), "outside": str(self.root)}):
            with self.subTest(selection=selection), patch.object(muse, "load_avatar_data") as load:
                with self.assertRaisesRegex(ValueError, "MYNAH_MUSETALK_BAKE_ROOT"):
                    muse.MuseTalkEngine(selection, "models", "repo")
                load.assert_not_called()

    def test_musetalk_rejected_session_and_preload_leave_cache_untouched(self):
        avatar = self.trusted_bake()
        link = avatar.with_name("link")
        link.symlink_to(avatar)
        engine = muse_engine()
        service = common.AvatarSessionServicer(engine, self.dims)
        unpickle = self.enter(patch.object(muse.pickle, "load", return_value=[(0, 0, 4, 4)]))
        load = self.enter(patch.object(muse.torch, "load", return_value=[Mock(shape=(1, 8, 32, 32))]))
        read = self.enter(patch.object(muse.cv2, "imread", return_value=np.full((4, 4, 3), ord("C"), np.uint8)))
        self.enter(patch.object(muse.cv2, "cvtColor", side_effect=lambda img, code: img))
        self.assertTrue(service.Preload(Frame(avatar=str(link)), None).ready)
        self.assert_face(service, str(link), b"C" * 48)
        self.assert_face(service, "", b"A" * 48, "default")
        before = engine.avatars.copy()
        self.assertEqual(engine._lru, [str(link), "A"])
        for mock in (unpickle, load, read):
            mock.reset_mock()

        outside = self.root / "bakes-other"
        outside.mkdir()
        link.unlink()
        link.symlink_to(outside)  # Cache hits must also honor the boundary.
        for path in (link, outside, avatar.parent):
            with self.subTest(path=path):
                self.assertIn("MYNAH_MUSETALK_BAKE_ROOT", self.assert_rejected(service, str(path)))
                with self.assertLogs("avatar-worker", level="WARNING"):
                    reply = service.Preload(Frame(avatar=str(path)), None)
                self.assertFalse(reply.ready)
                self.assertEqual(engine.active_avatar, "A")
                self.assertIs(engine.frame_list, before["A"]["frames"])
                self.assertEqual(engine._lru, [str(link), "A"])
                self.assertEqual(engine.avatars, before)
        for mock in (unpickle, load, read):
            mock.assert_not_called()

    def test_musetalk_checks_all_artifacts_before_deserializing(self):
        avatar = self.trusted_bake()
        (avatar / "avator_info.json").touch()
        engine = muse_engine()
        unpickle = self.enter(patch.object(muse.pickle, "load"))
        load = self.enter(patch.object(muse.torch, "load"))
        read = self.enter(patch.object(muse.cv2, "imread"))
        for name in ("coords.pkl", "mask_coords.pkl", "latents.pt", "avator_info.json",
                     "full_imgs", "mask", "full_imgs/0000.png", "mask/0000.png"):
            with self.subTest(name=name):
                path = avatar / name
                outside = self.root / "moved"
                path.rename(outside)
                path.symlink_to(outside)
                with self.assertRaisesRegex(ValueError, "MYNAH_MUSETALK_BAKE_ROOT"):
                    engine.load_avatar(str(avatar))
                with self.assertRaisesRegex(ValueError, "MYNAH_MUSETALK_BAKE_ROOT"):
                    engine.preload_avatar(str(avatar))
                path.unlink()
                outside.rename(path)
        for mock in (unpickle, load, read):
            mock.assert_not_called()
        self.assertEqual(engine._lru, ["A"])
        self.assertIs(engine.frame_list, engine.avatars["A"]["frames"])

    def test_musetalk_rejected_output_never_removes_or_creates_directories(self):
        avatar = self.trusted_bake()
        escape = avatar.with_name("escape")
        escape.symlink_to(self.root)
        alias = avatar.with_name("alias")
        alias.symlink_to(avatar)
        with patch.object(bake.shutil, "rmtree") as remove, patch.object(bake.os, "makedirs") as create, \
                patch.object(bake, "load_musetalk") as imports:
            for path in (avatar.parent, self.root, escape, escape / "new", alias):
                argv = ["bake", "--frames", "frames", "--out", str(path)]
                with self.subTest(path=path), patch.object(sys, "argv", argv), self.assertRaises(ValueError):
                    bake.main()
            imports.assert_not_called()
            remove.assert_not_called()
            create.assert_not_called()

    def test_musetalk_bake_can_prepare_allowed_output(self):
        avatar = self.trusted_bake()
        new = avatar.parent / "nested" / ".staging-1"
        for path in (avatar, new, self.root / "legacy"):
            if path.name == "legacy":
                os.environ["MYNAH_MUSETALK_BAKE_ROOT"] = ""
            argv = ["bake", "--frames", str(self.root / "empty"), "--out", str(path)]
            with self.subTest(path=path), patch.object(sys, "argv", argv), \
                    patch.object(bake, "load_musetalk", return_value=(None, None, None)):
                with self.assertRaisesRegex(SystemExit, "no frames"):
                    bake.main()
                self.assertTrue((path / "full_imgs").is_dir())
                self.assertTrue((path / "mask").is_dir())
                self.assertFalse((path / "latents.pt").exists())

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
