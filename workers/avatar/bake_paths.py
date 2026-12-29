"""Opt-in filesystem boundary for MuseTalk bakes."""
import os
from pathlib import Path


def bake_root():
    """Resolve the configured directory once per operation. Empty means legacy paths."""
    value = os.environ.get("MYNAH_MUSETALK_BAKE_ROOT")
    if not value:
        return None
    root = Path(value)
    if not root.is_absolute() or not root.is_dir():
        raise ValueError("MYNAH_MUSETALK_BAKE_ROOT must be an existing absolute directory")
    return root.resolve(strict=True)


def _existing_ancestor(path):
    # Stop at a dangling symlink too. Strict resolution must reject it
    # instead of treating its target as a directory we can safely create.
    while True:
        try:
            path.lstat()
            return path
        except FileNotFoundError:
            if path.name in ("", ".."):
                raise ValueError(f"invalid MuseTalk bake path: {path!r}") from None
            path = path.parent


def bake_path(path, root, *, allow_missing=False):
    """Return a canonical proper descendant of root, or the original path if disabled."""
    if root is None:
        return path
    if not path:
        raise ValueError("empty MuseTalk bake path")
    candidate = Path(path)
    try:
        ancestor = _existing_ancestor(candidate) if allow_missing else candidate
        resolved = ancestor.resolve(strict=True)
    except (OSError, RuntimeError) as exc:
        raise ValueError(f"cannot resolve MuseTalk bake path: {path!r}") from exc
    if candidate != ancestor:
        if not resolved.is_dir():
            raise ValueError(f"invalid MuseTalk bake directory: {ancestor}")
        resolved /= candidate.relative_to(ancestor)
    if root not in resolved.parents:
        raise ValueError(f"MuseTalk bake path must be below MYNAH_MUSETALK_BAKE_ROOT: {path!r}")
    return str(resolved)
