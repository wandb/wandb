from __future__ import annotations

import platform
from pathlib import Path, PurePath
from typing import Any

from pytest import mark, param, raises, skip
from pytest_mock import MockerFixture
from wandb.sdk.artifacts._validators import validate_fspath
from wandb.sdk.artifacts.artifact import Artifact
from wandb.sdk.artifacts.artifact_manifest_entry import ArtifactManifestEntry


@mark.parametrize(
    ["kwargs", "expected_repr"],
    [
        param(
            dict(
                path="foo",
                digest="",
                ref="baz",
                birth_artifact_id="qux",
                size=123,
                extra={"quux": "corge"},
                local_path="grault",
            ),
            "ArtifactManifestEntry(path='foo', digest='', ref='baz', birth_artifact_id='qux', size=123, extra={'quux': 'corge'}, local_path='grault', skip_cache=False)",
            id="full",
        ),
        param(
            dict(path="foo", digest="bar", ref="", birth_artifact_id="", size=0),
            "ArtifactManifestEntry(path='foo', digest='bar', ref='', birth_artifact_id='', size=0, skip_cache=False)",
            id="blank",
        ),
        param(
            dict(path="foo", digest="barr"),
            "ArtifactManifestEntry(path='foo', digest='barr', skip_cache=False)",
            id="short",
        ),
    ],
)
def test_manifest_entry_repr(kwargs: dict[str, Any], expected_repr: str):
    entry = ArtifactManifestEntry(**kwargs)
    assert repr(entry) == expected_repr


@mark.parametrize(
    "cache_path",
    [
        param(Path("default_cache"), id="flat-relative-path"),
        param(Path("nested/default_cache"), id="nested-relative-path"),
    ],
)
def test_manifest_download(mocker: MockerFixture, tmp_path: Path, cache_path: Path):
    artifact = Artifact("mnist", type="dataset")
    entry = ArtifactManifestEntry(path="foo", digest="barr")

    # FIXME: Find a way to set up this test without setting private attributes directly
    entry._parent_artifact = artifact

    # With skip_cache, the storage policy downloads straight to the destination.
    dest_path = tmp_path / cache_path
    dest_path.parent.mkdir(parents=True, exist_ok=True)
    dest_path.write_text("")
    mocker.patch.object(
        artifact.manifest.storage_policy, "load_reference", return_value=dest_path
    )
    mocker.patch.object(
        artifact.manifest.storage_policy, "load_file", return_value=dest_path
    )

    entry.path = cache_path
    fpath = PurePath(entry.download(root=tmp_path, skip_cache=True))
    assert Path(fpath) == tmp_path / cache_path


@mark.parametrize(
    "entry_path",
    [
        param("default_cache", id="flat-relative-path"),
        param("nested/default_cache", id="nested-relative-path"),
    ],
)
def test_validate_fspath_on_manifest_entry_path(tmp_path, entry_path):
    entry = ArtifactManifestEntry(path=entry_path, digest="barr")

    assert Path(validate_fspath(tmp_path, entry.path)) == tmp_path / entry_path


@mark.parametrize(
    "invalid_path",
    [
        "../outside.txt",  # Relative path via parent directory traversal.
        "/outside.txt",  # Absolute path from the POSIX root.
        "C:\\outside.txt",  # Absolute path from a Windows drive root.
    ],
)
def test_manifest_download_rejects_invalid_path(mocker, tmp_path, invalid_path):
    artifact = Artifact("mnist", type="dataset")
    entry = ArtifactManifestEntry(path=invalid_path, digest="barr")

    # FIXME: Find a way to set up this test without setting private attributes directly
    entry._parent_artifact = artifact

    load_file_spy = mocker.spy(artifact.manifest.storage_policy, "load_file")

    with raises(ValueError, match="Invalid artifact path"):
        entry.download(root=tmp_path, skip_cache=True)

    load_file_spy.assert_not_called()


def test_manifest_download_skip_cache_uses_written_path(mocker, tmp_path):
    artifact = Artifact("mnist", type="dataset")
    entry = ArtifactManifestEntry(path="report:v1.txt", digest="barr")

    # FIXME: Find a way to set up this test without setting private attributes directly
    entry._parent_artifact = artifact

    def load_file(artifact, entry, dest_path, executor):
        Path(dest_path).write_text("contents")
        return dest_path

    load_file_mock = mocker.patch.object(
        artifact.manifest.storage_policy, "load_file", side_effect=load_file
    )
    # On Windows the file is written with ':' replaced by '-'.
    mocker.patch("wandb.sdk.lib.filesystem.platform.system", return_value="Windows")

    path = entry.download(root=tmp_path, skip_cache=True)

    assert path == str(tmp_path / "report-v1.txt")
    assert load_file_mock.call_args.kwargs["dest_path"] == path


def test_manifest_download_rejects_symlink_out_of_root(mocker, tmp_path):
    outside = tmp_path / "outside"
    outside.mkdir()
    root = tmp_path / "root"
    root.mkdir()
    (root / "bundle").symlink_to(outside, target_is_directory=True)

    artifact = Artifact("mnist", type="dataset")
    entry = ArtifactManifestEntry(path="bundle/file.txt", digest="barr")

    # FIXME: Find a way to set up this test without setting private attributes directly
    entry._parent_artifact = artifact

    load_file_spy = mocker.spy(artifact.manifest.storage_policy, "load_file")

    with raises(ValueError, match="through a symlink"):
        entry.download(root=root)

    # On Windows the file is written with ':' replaced by '-'.
    (root / "bun-dle").symlink_to(outside, target_is_directory=True)
    colon_entry = ArtifactManifestEntry(path="bun:dle/file.txt", digest="barr")
    colon_entry._parent_artifact = artifact
    mocker.patch("wandb.sdk.lib.filesystem.platform.system", return_value="Windows")

    with raises(ValueError, match="through a symlink"):
        colon_entry.download(root=root)

    load_file_spy.assert_not_called()
    assert not (outside / "file.txt").exists()


def test_manifest_download_follows_symlink_to_respelled_root(mocker, tmp_path):
    root = tmp_path / "Downloads"
    root.mkdir()
    respelled_root = tmp_path / "downloads"
    if not respelled_root.exists():
        skip("needs a case-insensitive filesystem")
    (root / "target").mkdir()
    (root / "link").symlink_to(respelled_root / "target", target_is_directory=True)

    artifact = Artifact("mnist", type="dataset")
    entry = ArtifactManifestEntry(path="link/file.txt", digest="barr")

    # FIXME: Find a way to set up this test without setting private attributes directly
    entry._parent_artifact = artifact

    def load_file(artifact, entry, dest_path, executor):
        Path(dest_path).write_text("contents")
        return dest_path

    mocker.patch.object(
        artifact.manifest.storage_policy, "load_file", side_effect=load_file
    )

    entry.download(root=root, skip_cache=True)

    assert (root / "target" / "file.txt").read_text() == "contents"


@mark.skipif(platform.system() == "Windows", reason="relies on ELOOP")
def test_manifest_download_symlink_loop_raises_oserror(mocker, tmp_path):
    (tmp_path / "loop").symlink_to(tmp_path / "loop")

    artifact = Artifact("mnist", type="dataset")
    entry = ArtifactManifestEntry(path="loop/file.txt", digest="barr")

    # FIXME: Find a way to set up this test without setting private attributes directly
    entry._parent_artifact = artifact

    with raises(OSError):
        entry.download(root=tmp_path)


@mark.parametrize("skip_cache", [False, True])
def test_manifest_download_rejects_existing_directory(mocker, tmp_path, skip_cache):
    directory = tmp_path / "file.txt"
    directory.mkdir(mode=0o700)
    (directory / "child").write_text("kept")

    artifact = Artifact("mnist", type="dataset")
    entry = ArtifactManifestEntry(path="file.txt", digest="barr")

    # FIXME: Find a way to set up this test without setting private attributes directly
    entry._parent_artifact = artifact

    load_file_spy = mocker.spy(artifact.manifest.storage_policy, "load_file")

    with raises(IsADirectoryError):
        entry.download(root=tmp_path, skip_cache=skip_cache)

    load_file_spy.assert_not_called()
    assert [p.name for p in directory.iterdir()] == ["child"]
    assert directory.stat().st_mode & 0o777 == 0o700 or platform.system() == "Windows"
