from __future__ import annotations

import contextlib
import ctypes
import dataclasses
import errno
import logging
import os
import platform
import re
import shutil
import tempfile
import threading
from collections.abc import Generator, Iterable
from pathlib import Path, PurePath
from typing import IO, Any, BinaryIO, Literal, NewType, TypedDict

from wandb.sdk.lib.paths import StrPath
from wandb.sdk.wandb_settings import Settings

GlobStr = NewType("GlobStr", str)

logger = logging.getLogger(__name__)

PolicyName = Literal["now", "live", "end"]

# https://en.wikipedia.org/wiki/Filename#Comparison_of_filename_limitations
PROBLEMATIC_PATH_CHARS = "".join(chr(i) for i in range(32)) + ':"*<>?|'


class FilesDict(TypedDict):
    files: Iterable[tuple[GlobStr, PolicyName]]


def mkdir_exists_ok(dir_name: StrPath) -> None:
    """Create `dir_name` and any parent directories if they don't exist.

    Raises:
        FileExistsError: if `dir_name` exists and is not a directory.
        PermissionError: if `dir_name` is not writable.
    """
    try:
        os.makedirs(dir_name, exist_ok=True)
    except FileExistsError as e:
        raise FileExistsError(f"{dir_name!s} exists and is not a directory") from e
    except PermissionError as e:
        raise PermissionError(f"{dir_name!s} is not writable") from e


def path_fallbacks(path: StrPath) -> Generator[str, None, None]:
    """Yield variations of `path` that may exist on the filesystem.

    Return a sequence of paths that should be checked in order for existence or
    create-ability. Essentially, keep replacing "suspect" characters until we run out.
    """
    path = str(path)
    root, tail = os.path.splitdrive(path)
    yield os.path.join(root, tail)
    for char in PROBLEMATIC_PATH_CHARS:
        if char in tail:
            tail = tail.replace(char, "-")
            yield os.path.join(root, tail)


def mkdir_allow_fallback(dir_name: StrPath) -> StrPath:
    """Create `dir_name`, removing invalid path characters if necessary.

    Returns:
        The path to the created directory, which may not be the original path.
    """
    for new_name in path_fallbacks(dir_name):
        try:
            os.makedirs(new_name, exist_ok=True)
            if Path(new_name) != Path(dir_name):
                logger.warning(f"Creating '{new_name}' instead of '{dir_name}'")
            return Path(new_name) if isinstance(dir_name, Path) else new_name
        except (ValueError, NotADirectoryError):
            pass
        except OSError as e:
            if e.errno != 22:
                raise

    raise OSError(f"Unable to create directory '{dir_name}'")


def files_in(path: StrPath) -> Generator[os.DirEntry, None, None]:
    """Yield a directory entry for each file under a given path (recursive)."""
    if not os.path.isdir(path):
        return
    for entry in os.scandir(path):
        if entry.is_dir():
            yield from files_in(entry.path)
        else:
            yield entry


class WriteSerializingFile:
    """Wrapper for a file object that serializes writes."""

    def __init__(self, f: BinaryIO) -> None:
        self.lock = threading.Lock()
        self.f = f

    def write(self, *args, **kargs) -> None:  # type: ignore
        self.lock.acquire()
        try:
            self.f.write(*args, **kargs)
            self.f.flush()
        finally:
            self.lock.release()

    def close(self) -> None:
        self.lock.acquire()  # wait for pending writes
        try:
            self.f.close()
        finally:
            self.lock.release()


class CRDedupedFile(WriteSerializingFile):
    def __init__(self, f: BinaryIO) -> None:
        super().__init__(f=f)
        self._buff = b""

    def write(self, data) -> None:  # type: ignore
        lines = re.split(b"\r\n|\n", data)
        ret = []  # type: ignore
        for line in lines:
            if line[:1] == b"\r":
                if ret:
                    ret.pop()
                elif self._buff:
                    self._buff = b""
            line = line.split(b"\r")[-1]
            if line:
                ret.append(line)
        if self._buff:
            ret.insert(0, self._buff)
        if ret:
            self._buff = ret.pop()
        super().write(b"\n".join(ret) + b"\n")

    def close(self) -> None:
        if self._buff:
            super().write(self._buff)
        super().close()


def copy_or_overwrite_changed(source_path: StrPath, target_path: StrPath) -> StrPath:
    """Copy source_path to target_path, unless it already exists with the same mtime.

    We liberally add write permissions to deal with the case of multiple users needing
    to share the same cache or run directory.

    Args:
        source_path: The path to the file to copy.
        target_path: The path to copy the file to.

    Returns:
        The path to the copied file (which may be different from target_path).
    """
    return_type = type(target_path)

    target_path = system_preferred_path(target_path, warn=True)

    need_copy = (
        not os.path.isfile(target_path)
        or os.stat(source_path).st_mtime != os.stat(target_path).st_mtime
    )

    permissions_plus_write = os.stat(source_path).st_mode
    if need_copy:
        dir_name, file_name = os.path.split(target_path)
        target_path = os.path.join(mkdir_allow_fallback(dir_name), file_name)
        try:
            # Use copy2 to preserve file metadata (including modified time).
            shutil.copy2(source_path, target_path)
        except PermissionError:
            # If the file is read-only try to make it writable.
            try:
                os.chmod(target_path, permissions_plus_write)
                shutil.copy2(source_path, target_path)
            except PermissionError as e:
                raise PermissionError("Unable to overwrite '{target_path!s}'") from e
        # Prevent future permissions issues by universal write permissions now.
        os.chmod(target_path, permissions_plus_write)

    return return_type(target_path)  # type: ignore  # 'os.PathLike' is abstract.


@contextlib.contextmanager
def safe_open(
    path: StrPath, mode: str = "r", *args: Any, **kwargs: Any
) -> Generator[IO, None, None]:
    """Open a file, ensuring any changes only apply atomically after close.

    This context manager ensures that even unsuccessful writes will not leave a "dirty"
    file or overwrite good data, and that all temp data is cleaned up.

    The semantics and behavior are intended to be nearly identical to the built-in
    open() function. Differences:
        - It creates any parent directories that don't exist, rather than raising.
        - In 'x' mode, it checks at the beginning AND end of the write and fails if the
            file exists either time.
    """
    path = Path(path).resolve()
    path.parent.mkdir(parents=True, exist_ok=True)

    if "x" in mode and path.exists():
        raise FileExistsError(f"{path!s} already exists")

    if "r" in mode and "+" not in mode:
        # This is read-only, so we can just open the original file.
        # TODO (hugh): create a reflink and read from that.
        with path.open(mode, *args, **kwargs) as f:
            yield f
        return

    with tempfile.TemporaryDirectory(dir=path.parent) as tmp_dir:
        tmp_path = Path(tmp_dir) / path.name

        if ("r" in mode or "a" in mode) and path.exists():
            # We need to copy the original file in order to support reads and appends.
            # TODO (hugh): use reflinks to avoid the copy on platforms that support it.
            shutil.copy2(path, tmp_path)

        with tmp_path.open(mode, *args, **kwargs) as f:
            yield f
            f.flush()
            os.fsync(f.fileno())

        if "x" in mode:
            # Ensure that if another process has beaten us to writing the file we raise
            # rather than overwrite. os.link() atomically creates a hard link to the
            # target file and will raise FileExistsError if the target already exists.
            os.link(tmp_path, path)
            os.unlink(tmp_path)
        else:
            tmp_path.replace(path)


def safe_copy(source_path: StrPath, target_path: StrPath) -> StrPath:
    """Copy a file atomically.

    Copying is not usually atomic, and on operating systems that allow multiple
    writers to the same file, the result can get corrupted. If two writers copy
    to the same file, the contents can become interleaved.

    We mitigate the issue somewhat by copying to a temporary file first and
    then renaming. Renaming is atomic: if process 1 renames file A to X and
    process 2 renames file B to X, then X will either contain the contents
    of A or the contents of B, not some mixture of both.
    """
    # TODO (hugh): check that there is enough free space.
    output_path = Path(target_path).resolve()
    output_path.parent.mkdir(parents=True, exist_ok=True)
    _copy_and_replace(source_path, output_path)
    return target_path


def _copy_and_replace(source_path: StrPath, output_path: Path) -> None:
    # Stage beside the destination; replace the directory entry, not its link target.
    with tempfile.TemporaryDirectory(dir=output_path.parent) as tmp_dir:
        tmp_path = (Path(tmp_dir) / Path(source_path).name).with_suffix(".tmp")
        shutil.copy2(source_path, tmp_path)
        tmp_path.replace(output_path)


def validate_non_media_destination(path: PurePath) -> None:
    """Reject writes to digest-named run files reserved for online cleanup."""
    # Media.bind_to_run uses key_step_<digest>; EvalTables use the digest alone.
    if len(path.parts) < 3 or path.parts[0].casefold() != "media":
        return
    directory = path.parts[1].casefold()
    if directory == "eval_tables":
        reserved = re.match(r"[0-9a-f]{30}(?:[.]|$)", path.name, re.IGNORECASE)
    elif directory in {"images", "audio", "videos"}:
        reserved = re.search(r"_[0-9a-f]{20}(?:[.]|$)", path.name, re.IGNORECASE)
    else:
        return
    if reserved:
        raise ValueError(
            f"{path} is reserved for SDK media when delete_media_after_upload is enabled. "
            "Choose a different destination."
        )


def copy_media_file(source_path: str, target_path: str) -> None:
    """Atomically copy a file into the run directory

    Raises shutil.SameFileError like shutil.copy.
    """

    if os.path.exists(target_path) and os.path.samefile(source_path, target_path):
        raise shutil.SameFileError(
            f"{source_path!r} and {target_path!r} are the same file"
        )

    _copy_and_replace(source_path, Path(target_path))


def _reflink_linux(existing_path: Path, new_path: Path) -> None:
    """Create a reflink to `existing_path` at `new_path` on Linux."""
    import fcntl

    FICLONE = 0x40049409  # magic number from <linux/fs.h>  # noqa: N806
    with open(existing_path, "rb") as t_f, open(new_path, "wb+") as l_f:
        fcntl.ioctl(l_f.fileno(), FICLONE, t_f.fileno())


def _reflink_macos(existing_path: Path, new_path: Path) -> None:
    try:
        clib = ctypes.CDLL("libc.dylib", use_errno=True)
    except (FileNotFoundError, OSError) as e:
        if ctypes.get_errno() != errno.ENOENT and not isinstance(e, FileNotFoundError):
            raise
        # Before macOS 11 (<Nov 2020) clib was in libSystem.dylib, so we can try there.
        clib = ctypes.CDLL("/usr/lib/libSystem.dylib", use_errno=True)

    try:
        clonefile = clib.clonefile
    except AttributeError:
        raise OSError(errno.ENOTSUP, "'clonefile' is not available on this system")

    clonefile.argtypes = (ctypes.c_char_p, ctypes.c_char_p, ctypes.c_int)
    clonefile.restype = ctypes.c_int

    if clonefile(os.fsencode(existing_path), os.fsencode(new_path), ctypes.c_int(0)):
        # Anything other than 0 is an error.
        err = ctypes.get_errno()
        raise OSError(err, os.strerror(err), existing_path)


def reflink(existing_path: StrPath, new_path: StrPath, overwrite: bool = False) -> None:
    """Create a reflink to `existing_path` at `new_path`.

    A reflink (reflective link) is a copy-on-write reference to a file. Once linked, the
    file and link are both "real" files (not symbolic or hard links) and each can be
    modified independently without affecting the other; however, they share the same
    underlying data blocks on disk so until one is modified they are "zero-cost" copies.

    Reflinks have all the functionality of copies, so we should use them wherever they
    are supported if we would otherwise copy a file. (This is not particularly radical--
    GNU `cp` defaults to `reflink=auto`, using it whenever available) However, support
    for them is limited to a small number of filesystems. They should work on:
    - Linux with a Btrfs or XFS filesystem (NOT ext4)
    - macOS 10.13 or later with an APFS filesystem (called clone files)

    Reflinks are also supported on Solaris and Windows with ReFSv2, but we haven't
    implemented support for them.

    Like hard links, a reflink can only be created on the same filesystem as the target.
    """
    if platform.system() == "Linux":
        link_fn = _reflink_linux
    elif platform.system() == "Darwin":
        link_fn = _reflink_macos
    else:
        raise OSError(
            errno.ENOTSUP, f"reflinks are not supported on {platform.system()}"
        )

    new_path = Path(new_path).resolve()
    existing_path = Path(existing_path).resolve()
    if new_path.exists():
        if not overwrite:
            raise FileExistsError(f"{new_path} already exists")
        logger.warning(f"Overwriting existing file {new_path}.")
        new_path.unlink()

    # Create any missing parent directories.
    new_path.parent.mkdir(parents=True, exist_ok=True)

    try:
        link_fn(existing_path, new_path)
    except OSError as e:
        base_msg = f"failed to create reflink from {existing_path} to {new_path}."
        if e.errno in (errno.EPERM, errno.EACCES):
            raise PermissionError(f"Insufficient permissions; {base_msg}") from e
        if e.errno == errno.ENOENT:
            raise FileNotFoundError(f"File not found; {base_msg}") from e
        if e.errno == errno.EXDEV:
            raise ValueError(f"Cannot link across filesystems; {base_msg}") from e
        if e.errno == errno.EISDIR:
            raise IsADirectoryError(f"Cannot reflink a directory; {base_msg}") from e
        if e.errno in (errno.EOPNOTSUPP, errno.ENOTSUP):
            raise OSError(
                errno.ENOTSUP,
                f"Filesystem does not support reflinks; {base_msg}",
            ) from e
        if e.errno == errno.EINVAL:
            raise ValueError(f"Cannot link file ranges; {base_msg}") from e
        raise


def check_exists(path: StrPath) -> StrPath | None:
    """Look for variations of `path` and return the first found.

    This exists to support former behavior around system-dependent paths; we used to use
    ':' in Artifact paths unless we were on Windows, but this has issues when e.g. a
    Linux machine is accessing an NTFS filesystem; we might need to look for the
    alternate path. This checks all the possible directories we would consider creating.
    """
    for dest in path_fallbacks(path):
        if os.path.exists(dest):
            return Path(dest) if isinstance(path, Path) else dest
    return None


def system_preferred_path(path: StrPath, warn: bool = False) -> StrPath:
    """Replace ':' with '-' in paths on Windows.

    Args:
        path: The path to convert.
        warn: Whether to warn if ':' is replaced.
    """
    if platform.system() != "Windows":
        return path
    head, tail = os.path.splitdrive(path)
    if warn and ":" in tail:
        logger.warning(f"Replacing ':' in {tail} with '-'")
    new_path = head + tail.replace(":", "-")
    return Path(new_path) if isinstance(path, Path) else new_path


@dataclasses.dataclass
class LinkStats:
    """Tracks statistics about file linking operations."""

    n_symlink: int = 0
    n_hardlink: int = 0
    n_copy: int = 0
    n_copy_downgraded: int = 0

    def record(
        self,
        mode: Literal["symlink", "hardlink", "copy"],
        downgraded: bool = False,
    ) -> None:
        """Record a file operation.

        Args:
            mode: Type of operation - "symlink", "hardlink", or "copy".
            downgraded: Whether policy was downgraded from "live" to "now".
        """
        if mode == "symlink":
            self.n_symlink += 1
        elif mode == "hardlink":
            self.n_hardlink += 1
        elif mode == "copy":
            self.n_copy += 1
            if downgraded:
                self.n_copy_downgraded += 1

    def emit_warnings(self) -> None:
        """Emit appropriate warnings based on recorded operations."""
        from wandb import termwarn

        if self.n_symlink:
            termwarn(
                f"Symlinked {self.n_symlink} file{'s' if self.n_symlink > 1 else ''} "
                "into the W&B run directory; call wandb.save again to sync new files."
            )

        if self.n_hardlink:
            termwarn(
                f"Linked {self.n_hardlink} file{'s' if self.n_hardlink > 1 else ''} "
                "into the W&B run directory (hardlinks); call wandb.save again to sync new files."
            )

        if self.n_copy:
            if self.n_copy_downgraded:
                termwarn(
                    f"Copied {self.n_copy} file{'s' if self.n_copy > 1 else ''} "
                    "(cross-volume or links unavailable). "
                    "Downgrading policy to 'now' for those files because live updates "
                    "won't propagate from the originals. Re-run wandb.save to resync, "
                    "or place your run directory on the same drive to enable hardlinks."
                )
            else:
                termwarn(
                    f"Copied {self.n_copy} file{'s' if self.n_copy > 1 else ''} "
                    "into the W&B run directory; call wandb.save again to sync new files."
                )


def validate_glob_path(glob_path: PurePath, base_path: PurePath) -> None:
    """Validate that glob path is within base path.

    Args:
        glob_path: The glob pattern path to validate.
        base_path: The base path that should contain the glob.

    Raises:
        ValueError: If validation fails.
    """
    if not str(glob_path).startswith(str(base_path)):
        raise ValueError("Glob may not walk above the base path")
    if glob_path == base_path:
        raise ValueError("Glob cannot be the same as the base path")

    relative_glob = glob_path.relative_to(base_path)
    if relative_glob.parts and relative_glob.parts[0] == "*":
        raise ValueError("Glob may not start with '*' relative to the base path")


def are_paths_on_same_drive(path1: Path, path2: Path) -> bool:
    """Check if two paths are on the same drive.

    This check is only relevant on Windows,
    since the concept of drives only exists on Windows.
    """
    if platform.system() != "Windows":
        return True

    try:
        path1_drive = path1.resolve().drive
        path2_drive = path2.resolve().drive
    except OSError:
        # If either path is not a valid Windows path, an OSError is raised.
        return False

    return path1_drive == path2_drive


def unlink_path(path: Path) -> None:
    """Best-effort removal of a pre-existing file/symlink/dir.

    Args:
        path: Path to remove.
    """
    with contextlib.suppress(FileNotFoundError):
        if path.is_symlink() or path.is_file():
            path.unlink()


def link_or_copy(
    settings: Settings,
    src: Path,
    dst: Path,
) -> Literal["symlink", "hardlink", "copy"]:
    """Link or copy a file using the best available method.

    Tries strategies in order: symlink -> hardlink -> copy.

    Args:
        src: Source file path (should be resolved/absolute).
        dst: Destination file path.
        allow_symlink: Whether to attempt symlinks before hardlinks.

    Returns:
        The strategy that succeeded.
    """
    if settings.symlink:
        try:
            dst.symlink_to(src, target_is_directory=src.is_dir())
        except (OSError, NotImplementedError):
            pass
        else:
            return "symlink"

    if are_paths_on_same_drive(src, dst.parent):
        try:
            os.link(str(src), str(dst))
        except OSError:
            pass
        else:
            return "hardlink"

    _copy_and_replace(src, dst)
    return "copy"


def link_or_copy_with_policy(
    settings: Settings,
    src: Path,
    dst: Path,
    requested_policy: PolicyName,
    stats: LinkStats,
) -> PolicyName:
    """Link or copy a file using the best available method.

    Tries strategies in order: symlink -> hardlink -> copy.
    Updates stats and returns the effective policy.

    Args:
        settings: wandb settings object with symlink preference.
        src: Source file path.
        dst: Destination file path.
        requested_policy: Requested upload policy ("live", "now", or "end").
        stats: Stats object to update with operation type.

    Returns:
        Effective policy after any necessary downgrade.
    """
    mode = link_or_copy(settings, src, dst)

    effective_policy = requested_policy
    downgraded = False
    if mode == "copy" and requested_policy == "live":
        downgraded = True
        effective_policy = "now"

    stats.record(mode, downgraded=downgraded)
    return effective_policy
