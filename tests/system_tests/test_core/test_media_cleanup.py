"""Tests for the `delete_media_after_upload` setting."""

from __future__ import annotations

import io
import multiprocessing
import pathlib
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from wsgiref.simple_server import make_server

import numpy as np
import pytest
import requests
import wandb
from PIL import Image as PILImage
from wandb.cli import cli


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


def test_keeps_media_when_offline_and_after_sync(wandb_backend_spy, runner, user):
    with wandb.init(
        entity=user,
        project="offline-media",
        mode="offline",
        settings=wandb.Settings(delete_media_after_upload=True),
    ) as run:
        run_dir = pathlib.Path(run.dir)
        run.log({"video": _video(0)})

    (video,) = _media_files(run_dir)
    contents = video.read_bytes()
    wandb.setup(settings=wandb.Settings(delete_media_after_upload=True))
    result = runner.invoke(cli.sync, [run.sync_dir])
    assert result.exit_code == 0, result.output

    with wandb_backend_spy.freeze() as snapshot:
        path = snapshot.history(run_id=run.id)[0]["video"]["path"]
        assert path in snapshot.uploaded_files(run_id=run.id)
    assert video.read_bytes() == contents
    assert _downloaded_file_bytes(run, path) == contents


@contextmanager
def _pending_media_urls(run, spy, *, fail=False):
    """Hold the first media URL request until Core processes the next publication."""
    requested = threading.Event()
    release = threading.Event()
    gql = spy.gql

    class Pending(gql.Capture):
        def _respond(self, query, variables):
            if release.is_set() or not any(
                p.startswith("media/") for p in variables["files"]
            ):
                return None
            requested.set()
            if release.wait(15) and fail:
                return gql.Constant(
                    content={"data": {"createRunFiles": {"files": []}}}
                ).respond(query, variables)
            return None

    spy.stub_gql(gql.Matcher(operation="CreateRunFiles"), Pending())
    try:
        yield requested
        # Sampled history is served by the same Sender that processes FilesRecords.
        run._interface.deliver_request_sampled_history().wait_or(timeout=10)
    finally:
        release.set()


@pytest.mark.parametrize("fail", [False, True], ids=["success", "failed-lookup"])
def test_republish_while_requesting_upload_url(wandb_backend_spy, fail):
    gql = wandb_backend_spy.gql
    lookups = gql.Capture()
    with wandb.init(settings=wandb.Settings(delete_media_after_upload=True)) as run:
        with _pending_media_urls(run, wandb_backend_spy, fail=fail) as requested:
            wandb_backend_spy.stub_gql(gql.Matcher(operation="CreateRunFiles"), lookups)
            run.log({"video": _video(0)}, commit=False)
            assert requested.wait(10)
            run.log({"video": _video(0)})

    with wandb_backend_spy.freeze() as snapshot:
        path = snapshot.history(run_id=run.id)[0]["video"]["path"]
    attempts = sum(path in req.variables["files"] for req in lookups.requests)
    assert attempts == (2 if fail else 1)
    assert _downloaded_file_bytes(run, path) == b"fake video 0"
    assert not (pathlib.Path(run.dir) / path).exists()


def test_republish_missing_media_while_batch_uploads(wandb_backend_spy):
    with wandb.init(settings=wandb.Settings(delete_media_after_upload=True)) as run:
        run_dir = pathlib.Path(run.dir)
        missing = run_dir / "media/missing.mp4"
        other = run_dir / "media/other.mp4"
        other.parent.mkdir(parents=True)
        other.write_bytes(b"other")
        with _pending_media_urls(run, wandb_backend_spy) as requested:
            # One FilesRecord puts both paths in the same batch before filtering.
            run._interface.publish_files(
                {"files": [("media/missing.mp4", "now"), ("media/other.mp4", "now")]},
                delete_after_upload=True,
            )
            assert requested.wait(10)
            missing.write_bytes(b"recreated")
            run._publish_file("media/missing.mp4", delete_after_upload=True)

    assert _downloaded_file_bytes(run, "media/other.mp4") == b"other"
    assert _downloaded_file_bytes(run, "media/missing.mp4") == b"recreated"
    assert not other.exists()
    assert not missing.exists()


def test_saved_end_copy_uploads_after_original_media_is_deleted(wandb_backend_spy):
    settings = wandb.Settings(delete_media_after_upload=True, symlink=True)
    with wandb.init(settings=settings) as run:
        run_dir = pathlib.Path(run.dir)
        with _pending_media_urls(run, wandb_backend_spy) as requested:
            run.log({"video": _video(0)})
            assert requested.wait(10)
            (source,) = _media_files(run_dir)
            (saved,) = run.save(source, base_path=source.parent, policy="end")

        _wait_for_media_deleted(run_dir)
        assert not source.exists()

    path = pathlib.Path(saved).relative_to(run_dir).as_posix()
    assert _downloaded_file_bytes(run, path) == b"fake video 0"


@pytest.mark.parametrize("alias", ["same-path", "symlink", "different-case"])
def test_end_save_keeps_pending_media(wandb_backend_spy, alias):
    with wandb.init(settings=wandb.Settings(delete_media_after_upload=True)) as run:
        run_dir = pathlib.Path(run.dir)
        with _pending_media_urls(run, wandb_backend_spy) as requested:
            run.log({"video": _video(0)})
            assert requested.wait(10)
            (video,) = _media_files(run_dir)
            saved = video
            if alias == "symlink":
                saved = run_dir / "saved.mp4"
                saved.symlink_to(video)
            elif alias == "different-case":
                saved = video.with_name(video.name.upper())
                if not saved.exists():
                    pytest.skip("case-sensitive filesystem")
            run.save(saved, base_path=run_dir, policy="end", glob=False)

    assert video.read_bytes() == b"fake video 0"
    for name in {
        video.relative_to(run_dir).as_posix(),
        saved.relative_to(run_dir).as_posix(),
    }:
        assert _downloaded_file_bytes(run, name) == b"fake video 0"


def test_cleanup_skips_symlinked_media_directory(wandb_backend_spy):
    with wandb.init(settings=wandb.Settings(delete_media_after_upload=True)) as run:
        run_dir = pathlib.Path(run.dir)
        alias = run_dir / "media/videos/alias"
        alias.parent.mkdir(parents=True)
        alias.symlink_to("../..", target_is_directory=True)
        run.log({"alias/video": _video(0)})

    with wandb_backend_spy.freeze() as snapshot:
        path = snapshot.history(run_id=run.id)[0]["alias/video"]["path"]
    assert (run_dir / pathlib.Path(path).name).read_bytes() == b"fake video 0"
    assert _downloaded_file_bytes(run, path) == b"fake video 0"


@contextmanager
def _pending_video_transfer(run, spy, *, status="200 OK"):
    """Pause a PUT after reading its bytes but before reporting success or failure."""
    received = threading.Event()
    release = threading.Event()
    bodies = []

    def upload(environ, start_response):
        bodies.append(environ["wsgi.input"].read(int(environ["CONTENT_LENGTH"])))
        received.set()
        release.wait(15)
        start_response(status, [])
        return [b""]

    name = "media/video.mp4"
    gql = spy.gql
    with make_server("127.0.0.1", 0, upload) as server, ThreadPoolExecutor(1) as pool:
        server.timeout = 10
        url = f"http://127.0.0.1:{server.server_port}/video"
        files = [{"name": name, "uploadUrl": url}]
        spy.stub_gql(
            gql.Matcher(operation="CreateRunFiles", variables={"files": [name]}),
            gql.once(content={"data": {"createRunFiles": {"files": files}}}),
        )
        request = pool.submit(server.handle_request)
        run._publish_file(name, delete_after_upload=True)
        try:
            assert received.wait(10)
            assert bodies == [b"original"]
            yield
        finally:
            release.set()
            request.result(timeout=10)


@pytest.mark.parametrize("symlink", [False, True], ids=["file", "symlink-target"])
def test_replacement_during_media_upload_survives(wandb_backend_spy, tmp_path, symlink):
    settings = wandb.Settings(
        delete_media_after_upload=True, x_disable_meta=True, x_save_requirements=False
    )
    with wandb.init(settings=settings) as run:
        video = pathlib.Path(run.dir) / "media/video.mp4"
        video.parent.mkdir(parents=True)
        target = tmp_path / "source.mp4" if symlink else video
        target.write_bytes(b"original")
        if symlink:
            video.symlink_to(target)
        with _pending_video_transfer(run, wandb_backend_spy):
            replacement = target.with_suffix(".tmp")
            replacement.write_bytes(b"replacement")
            replacement.replace(target)

    assert video.read_bytes() == b"replacement"


@pytest.mark.parametrize(
    "fail_transfer", [False, True], ids=["failed-url", "failed-put"]
)
def test_republish_during_media_upload(wandb_backend_spy, fail_transfer):
    settings = wandb.Settings(
        delete_media_after_upload=True, x_disable_meta=True, x_save_requirements=False
    )
    with wandb.init(settings=settings) as run:
        video = pathlib.Path(run.dir) / "media/video.mp4"
        video.parent.mkdir(parents=True)
        video.write_bytes(b"original")
        status = "400 Bad Request" if fail_transfer else "200 OK"
        with _pending_video_transfer(run, wandb_backend_spy, status=status):
            with _pending_media_urls(
                run, wandb_backend_spy, fail=not fail_transfer
            ) as requested:
                run._publish_file("media/video.mp4", delete_after_upload=True)
                assert requested.wait(10)

    if fail_transfer:
        assert _downloaded_file_bytes(run, "media/video.mp4") == b"original"
        assert not video.exists()
    else:
        # The old transfer cannot delete the newer publication, even if its URL failed.
        assert video.read_bytes() == b"original"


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
