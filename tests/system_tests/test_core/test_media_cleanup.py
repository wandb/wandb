"""Tests for the `delete_media_after_upload` setting."""

from __future__ import annotations

import io
import multiprocessing
import pathlib
import time

import numpy as np
import pytest
import requests
import wandb
from PIL import Image as PILImage


def _video(i: int) -> wandb.Video:
    """Returns a Video with content that's unique to `i`."""
    return wandb.Video(io.BytesIO(f"fake video {i}".encode()), format="mp4")


def _media_files(run_dir: pathlib.Path) -> list[pathlib.Path]:
    return [p for p in (run_dir / "media").rglob("*") if p.is_file()]


def _wait_for_media_deleted(run_dir: pathlib.Path, timeout: float = 30) -> None:
    deadline = time.monotonic() + timeout
    while _media_files(run_dir) and time.monotonic() < deadline:
        time.sleep(0.1)


def _downloaded_file_bytes(run: wandb.Run, path: str) -> bytes:
    url = wandb.Api().run(run.path).file(path).direct_url
    response = requests.get(url, timeout=10)
    response.raise_for_status()
    return response.content


def test_log_cleans_up_files(wandb_backend_spy, tmp_path):
    source = tmp_path / "image.png"
    PILImage.new("L", (3, 2), 128).save(source)

    with wandb.init(settings=wandb.Settings(delete_media_after_upload=True)) as run:
        run_dir = pathlib.Path(run.dir)
        run.log({"image": wandb.Image(source)})
        _wait_for_media_deleted(run_dir)
        assert _media_files(run_dir) == []

    with wandb_backend_spy.freeze() as snapshot:
        path = snapshot.history(run_id=run.id)[0]["image"]["path"]

    assert not (run_dir / path).exists()
    assert _downloaded_file_bytes(run, path) == source.read_bytes()


def test_keeps_saved_images_and_masks(wandb_backend_spy):
    with wandb.init(settings=wandb.Settings(delete_media_after_upload=True)) as run:
        run_dir = pathlib.Path(run.dir)
        saved = run_dir / "media" / "images" / "saved.png"
        saved.parent.mkdir(parents=True)
        PILImage.new("L", (2, 2)).save(saved)
        run.save(saved, base_path=run_dir, policy="now")
        image = wandb.Image(saved, masks={"labels": {"mask_data": np.zeros((2, 2))}})
        run.log({"image": image})

    with wandb_backend_spy.freeze() as snapshot:
        (row,) = snapshot.history(run_id=run.id).values()
        uploaded = snapshot.uploaded_files(run_id=run.id)
    image = row["image"]
    mask = image["masks"]["labels"]["path"]
    assert {saved.relative_to(run_dir).as_posix(), image["path"], mask} <= set(uploaded)
    assert saved.is_file()
    assert (run_dir / mask).is_file()
    assert not (run_dir / image["path"]).exists()


def test_logging_without_cleanup(wandb_backend_spy):
    with wandb.init() as run:
        run_dir = pathlib.Path(run.dir)
        run.log({"image": wandb.Image(np.zeros((2, 3), dtype=np.uint8))})

    with wandb_backend_spy.freeze() as snapshot:
        path = snapshot.history(run_id=run.id)[0]["image"]["path"]

    local_file = run_dir / path
    assert local_file.is_file()
    assert _downloaded_file_bytes(run, path) == local_file.read_bytes()


def test_keeps_media_when_offline():
    with wandb.init(
        mode="offline",
        settings=wandb.Settings(delete_media_after_upload=True),
    ) as run:
        run_dir = pathlib.Path(run.dir)
        run.log({"video": _video(0)})

    assert len(_media_files(run_dir)) == 1


def _relog_image_after_cleanup(run: wandb.Run) -> None:
    image = wandb.Image(np.zeros((2, 3), dtype=np.uint8))
    run.log({"single": image})
    run_dir = pathlib.Path(run.dir)
    _wait_for_media_deleted(run_dir)
    assert _media_files(run_dir) == []
    run.log({"batch": [image]})


@pytest.mark.parametrize("attached", [False, True], ids=["same-process", "attached"])
def test_relogging_with_cleaned_up_file_passes(wandb_backend_spy, attached):
    with wandb.init(settings=wandb.Settings(delete_media_after_upload=True)) as run:
        if attached:
            with multiprocessing.get_context("spawn").Pool(1) as pool:
                pool.apply(_relog_image_after_cleanup, (run,))
        else:
            _relog_image_after_cleanup(run)

    with wandb_backend_spy.freeze() as snapshot:
        history = snapshot.history(run_id=run.id)
        path = history[0]["single"]["path"]
        assert path in snapshot.uploaded_files(run_id=run.id)

    assert history[1]["batch"] == {
        "_type": "images/separated",
        "width": 3,
        "height": 2,
        "format": "png",
        "count": 1,
        "filenames": [path],
    }
    assert not (pathlib.Path(run.dir) / path).exists()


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
