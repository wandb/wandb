"""Tests for the `delete_media_after_upload` setting."""

from __future__ import annotations

import io
import multiprocessing
import pathlib
import time

import pytest
import wandb


def _video(i: int) -> wandb.Video:
    """Returns a Video with content that's unique to `i`."""
    return wandb.Video(io.BytesIO(f"fake video {i}".encode()), format="mp4")


def _media_files(run_dir: pathlib.Path) -> list[pathlib.Path]:
    return [p for p in (run_dir / "media").rglob("*") if p.is_file()]


def _wait_for_media_deleted(run_dir: pathlib.Path, timeout: float = 30) -> None:
    deadline = time.monotonic() + timeout
    while _media_files(run_dir) and time.monotonic() < deadline:
        time.sleep(0.1)


def _logged_media_paths(wandb_backend_spy, run_id: str, key: str) -> set[str]:
    """Returns the media file paths that the run's history refers to."""
    with wandb_backend_spy.freeze() as snapshot:
        history = snapshot.history(run_id=run_id)

    paths = set()
    for row in history.values():
        if key not in row:
            continue
        value = row[key]
        for video in value.get("videos", [value]):
            paths.add(video["path"])
    return paths


def test_deletes_uploaded_media_before_finish(wandb_backend_spy):
    num_videos = 5

    with wandb.init(
        settings=wandb.Settings(delete_media_after_upload=True),
    ) as run:
        run_dir = pathlib.Path(run.dir)
        for i in range(num_videos):
            run.log({"video": _video(i)})

        # Uploads are asynchronous, so wait for them to complete.
        _wait_for_media_deleted(run_dir)
        assert _media_files(run_dir) == []

    media_paths = _logged_media_paths(wandb_backend_spy, run.id, "video")
    assert len(media_paths) == num_videos
    with wandb_backend_spy.freeze() as snapshot:
        assert media_paths <= set(snapshot.uploaded_files(run_id=run.id))


def test_keeps_media_by_default(wandb_backend_spy):
    with wandb.init() as run:
        run_dir = pathlib.Path(run.dir)
        run.log({"video": _video(0)})

    assert len(_media_files(run_dir)) == 1
    media_paths = _logged_media_paths(wandb_backend_spy, run.id, "video")
    with wandb_backend_spy.freeze() as snapshot:
        assert media_paths <= set(snapshot.uploaded_files(run_id=run.id))


def test_keeps_media_when_offline():
    with wandb.init(
        mode="offline",
        settings=wandb.Settings(delete_media_after_upload=True),
    ) as run:
        run_dir = pathlib.Path(run.dir)
        run.log({"video": _video(0)})

    assert len(_media_files(run_dir)) == 1


def _log_same_media(run: wandb.Run, wait_for_deletion: bool) -> None:
    video = _video(0)
    run.log({"first": [video]})
    if wait_for_deletion:
        run_dir = pathlib.Path(run.dir)
        _wait_for_media_deleted(run_dir)
        assert _media_files(run_dir) == []
    run.log({"second": [video]})
    run.log({"third": video})


@pytest.mark.parametrize(
    ("wait_for_deletion", "attached"),
    [(False, False), (True, False), (True, True)],
    ids=["before-cleanup", "after-cleanup", "attached-after-cleanup"],
)
def test_logs_same_media_twice(wandb_backend_spy, wait_for_deletion, attached):
    with wandb.init(
        settings=wandb.Settings(delete_media_after_upload=True),
    ) as run:
        if attached:
            with multiprocessing.get_context("spawn").Pool(1) as pool:
                pool.apply(_log_same_media, (run, wait_for_deletion))
        else:
            _log_same_media(run, wait_for_deletion)

    # Every key refers to a file that was uploaded.
    with wandb_backend_spy.freeze() as snapshot:
        uploaded = set(snapshot.uploaded_files(run_id=run.id))
    for key in ["first", "second", "third"]:
        paths = _logged_media_paths(wandb_backend_spy, run.id, key)
        assert paths
        assert paths <= uploaded


def test_logs_table_of_videos(user, tmp_path):
    source = tmp_path / "video.mp4"
    source.write_bytes(b"file-backed video")
    video = wandb.Video(source)

    with wandb.init(
        settings=wandb.Settings(delete_media_after_upload=True),
    ) as run:
        run.log({"video": video})
        run_dir = pathlib.Path(run.dir)
        _wait_for_media_deleted(run_dir)
        assert _media_files(run_dir) == []

        table = wandb.Table(columns=["video"], data=[[video], [_video(0)]])
        run.log({"table": table})

    artifact = wandb.Api().artifact(
        f"{run.entity}/{run.project}/run-{run.id}-table:latest"
    )
    artifact_dir = pathlib.Path(artifact.download(root=tmp_path / "artifact"))
    assert sorted(v.read_bytes() for v in artifact_dir.rglob("*.mp4")) == [
        b"fake video 0",
        b"file-backed video",
    ]
