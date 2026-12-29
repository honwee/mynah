"""Filesystem-only regressions for the optional MuseTalk bake root."""
import os
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch

if __package__:
    from .bake_paths import bake_path, bake_root
else:
    from bake_paths import bake_path, bake_root


class BakePathsTest(unittest.TestCase):
    def setUp(self):
        temp = TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve() / "bakes"
        self.avatar = self.root / "avatar"
        self.avatar.mkdir(parents=True)
        self.outside = self.root.with_name("bakes-other")
        self.outside.mkdir()
        env = patch.dict(os.environ, MYNAH_MUSETALK_BAKE_ROOT=str(self.root))
        env.start()
        self.addCleanup(env.stop)

    def test_resolves_root_and_descendant(self):
        alias = self.root.with_name("catalog")
        alias.symlink_to(self.root)
        os.environ["MYNAH_MUSETALK_BAKE_ROOT"] = str(alias)
        (self.root / "link").symlink_to("avatar")
        self.assertEqual(bake_root(), self.root)
        self.assertEqual(bake_path(alias / "link", bake_root()), str(self.avatar))

    def test_root_itself_and_sibling_prefix_rejected(self):
        (self.root / "back").symlink_to(self.root)
        for path in (self.root, self.avatar / "..", self.root / "back", self.outside,
                     self.root / ".." / self.outside.name):
            with self.subTest(path=path), self.assertRaises(ValueError):
                bake_path(path, bake_root(), allow_missing=True)

    def test_nonexistent_stage_under_existing_ancestor(self):
        path = self.root / "new" / ".staging-1"
        with self.assertRaises(ValueError):
            bake_path(path, bake_root())
        self.assertEqual(bake_path(path, bake_root(), allow_missing=True), str(path))
        self.assertFalse(path.parent.exists())
        with self.assertRaises(ValueError):
            bake_path(self.outside / "new" / ".staging-1", bake_root(), allow_missing=True)

    def test_escaping_and_dangling_symlinks(self):
        link = self.root / "link"
        link.symlink_to(self.outside)
        dangling = self.root / "dangling"
        dangling.symlink_to(self.outside / "absent")
        for path in (link, link / "new" / ".staging-1", dangling, dangling / "new"):
            with self.subTest(path=path), self.assertRaises(ValueError):
                bake_path(path, bake_root(), allow_missing=True)

    def test_invalid_root_fails_closed(self):
        for value in ("relative", " ", str(self.root / "missing")):
            with self.subTest(value=value), self.assertRaisesRegex(ValueError, "MYNAH_MUSETALK_BAKE_ROOT"):
                os.environ["MYNAH_MUSETALK_BAKE_ROOT"] = value
                bake_root()

    def test_disabled_keeps_original_paths(self):
        for value in (None, ""):
            if value is None:
                del os.environ["MYNAH_MUSETALK_BAKE_ROOT"]
            else:
                os.environ["MYNAH_MUSETALK_BAKE_ROOT"] = value
            self.assertIsNone(bake_root())
            for path in ("../missing", str(self.root), str(self.outside)):
                self.assertEqual(bake_path(path, bake_root()), path)
