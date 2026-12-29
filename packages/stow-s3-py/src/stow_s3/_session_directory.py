"""Identity checks for ordinary session temporary directories only."""

from __future__ import annotations

import contextlib
import os
import stat
import tempfile
import warnings
from pathlib import Path


def warn_cleanup(message: str) -> None:
    # A warnings-as-errors policy must not replace a startup or callback failure.
    with contextlib.suppress(Exception):
        warnings.warn(message, RuntimeWarning, stacklevel=3)


def _verify(path: Path, fd: int) -> None:
    pinned = os.fstat(fd)
    current = path.lstat()
    if not pinned.st_ino or not stat.S_ISDIR(current.st_mode) or not os.path.samestat(pinned, current):
        raise OSError(f"directory identity changed: {path}")


class SessionDirectory:
    """Keep both original directories open so their inode numbers cannot be recycled."""

    def __init__(self) -> None:
        self._requested = Path(tempfile.gettempdir()).absolute()
        self._parent = self._requested.resolve(strict=True)
        self._pins: list[int] = []
        created = None
        try:
            self._parent_fd = self._pin(self._parent)
            created = tempfile.mkdtemp(prefix="stow-session-", dir=str(self._parent))
            self.path = Path(created)
            if self.path.parent != self._parent or not self.path.name.startswith("stow-session-"):
                raise OSError("unexpected temporary directory path")
            self._root_fd = self._pin(self.path)
            self._verify_parent()
        except BaseException:
            self._close_pins()
            if created is not None:
                warn_cleanup(f"Retained session directory {created}: could not verify ownership")
            raise

    def _pin(self, path: Path) -> int:
        original = path.lstat()
        fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
        self._pins.append(fd)
        if not os.path.samestat(original, os.fstat(fd)):
            raise OSError(f"directory changed during setup: {path}")
        _verify(path, fd)
        return fd

    def _verify_parent(self) -> None:
        if self._requested.resolve(strict=True) != self._parent:
            raise OSError("temporary parent changed")
        _verify(self._parent, self._parent_fd)

    def _close_pins(self) -> None:
        while self._pins:
            try:
                os.close(self._pins.pop())
            except OSError as error:
                warn_cleanup(f"Could not close session directory descriptor: {error}")

    def dispose(self, stopped: bool) -> None:
        try:
            if not stopped:
                raise OSError("server shutdown unconfirmed")
            self._verify_parent()
            _verify(self.path, self._root_fd)
            # Anchor removal to the pinned parent. There is no atomic
            # compare-and-rmdir; the temporary parent must be trusted.
            os.rmdir(self.path.name, dir_fd=self._parent_fd)
        except Exception as error:
            warn_cleanup(f"Retained session directory {self.path}: {error}")
        finally:
            self._close_pins()
