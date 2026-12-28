from __future__ import annotations

import errno
import platform
from pathlib import Path
from typing import Any

import responses
from pytest import fixture, mark, param, raises
from wandb.sdk.artifacts._validators import validate_fspath
from wandb.sdk.artifacts.artifact import Artifact
from wandb.sdk.artifacts.artifact_manifest_entry import ArtifactManifestEntry
from wandb.sdk.lib.hashutil import md5_string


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


def _entry(path: str, url: str | None = None) -> ArtifactManifestEntry:
    entry = ArtifactManifestEntry(path=path, digest=md5_string("hello"), size=5)
    entry._parent_artifact = Artifact("mnist", type="dataset")
    entry._download_url = url
    return entry


@fixture
def file_url(artifact_file_cache):
    url = "https://storage.test/file"
    with responses.RequestsMock(assert_all_requests_are_fired=False) as http:
        http.get(url, body=b"hello")
        yield url


@mark.parametrize("path", ["file.txt", "nested/file.txt"])
def test_manifest_download(tmp_path, file_url, path):
    downloaded = _entry(path, file_url).download(root=tmp_path, skip_cache=True)
    assert Path(downloaded) == tmp_path / path
    assert Path(downloaded).read_bytes() == b"hello"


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
    entry = _entry(invalid_path)
    load_file = mocker.spy(entry.parent_artifact().manifest.storage_policy, "load_file")
    with raises(ValueError, match="Invalid artifact path"):
        entry.download(root=tmp_path, skip_cache=True)
    load_file.assert_not_called()


def test_skip_cache_uses_windows_path(mocker, tmp_path, file_url):
    entry = _entry("report:v1.txt", file_url)
    load_file = mocker.spy(entry.parent_artifact().manifest.storage_policy, "load_file")
    mocker.patch("wandb.sdk.lib.filesystem.platform.system", return_value="Windows")

    path = entry.download(root=tmp_path, skip_cache=True)

    assert path == str(tmp_path / "report-v1.txt")
    assert load_file.call_args.kwargs["dest_path"] == path


def test_download_rejects_symlink_at_windows_path(mocker, tmp_path):
    root = tmp_path / "root"
    root.mkdir()
    outside = tmp_path / "outside.txt"
    outside.write_bytes(b"hello")
    (root / "report-v1.txt").symlink_to(outside)
    mocker.patch("wandb.sdk.lib.filesystem.platform.system", return_value="Windows")

    with raises(ValueError, match="through a symlink"):
        _entry("report:v1.txt").download(root=root)


def test_download_rejects_outside_parent_even_if_file_links_back(tmp_path, file_url):
    root = tmp_path / "root"
    root.mkdir()
    (root / "dir").symlink_to(tmp_path, target_is_directory=True)
    # A direct download would replace this link in the outside directory.
    outside = tmp_path / "file.txt"
    outside.symlink_to(root / "target")

    with raises(ValueError, match="through a symlink"):
        _entry("dir/file.txt", file_url).download(root=root, skip_cache=True)
    assert outside.is_symlink()


def test_download_allows_symlink_inside_root(tmp_path, file_url):
    root = tmp_path / "Downloads"
    root.mkdir()
    # Exercise different spellings of the same directory on case-insensitive volumes.
    alias = tmp_path / "downloads"
    (root / "link").symlink_to(
        alias if alias.exists() else root, target_is_directory=True
    )

    _entry("link/file.txt", file_url).download(root=root, skip_cache=True)
    assert (root / "file.txt").read_bytes() == b"hello"


@mark.skipif(platform.system() == "Windows", reason="relies on ELOOP")
def test_download_symlink_loop(tmp_path):
    (tmp_path / "loop").symlink_to(tmp_path / "loop")
    with raises(OSError) as error:
        _entry("loop/file.txt").download(root=tmp_path)
    assert error.value.errno == errno.ELOOP


@mark.parametrize("skip_cache", [False, True])
def test_download_rejects_existing_directory(mocker, tmp_path, skip_cache):
    directory = tmp_path / "file.txt"
    directory.mkdir()
    mode = directory.stat().st_mode
    entry = _entry("file.txt")
    load_file = mocker.spy(entry.parent_artifact().manifest.storage_policy, "load_file")

    with raises(IsADirectoryError):
        entry.download(root=tmp_path, skip_cache=skip_cache)

    load_file.assert_not_called()
    assert not any(directory.iterdir())
    assert directory.stat().st_mode == mode
