import math
import os
import pathlib
import pickle
import signal
import subprocess
import sys
import threading
import time
from pathlib import Path
from textwrap import dedent
from uuid import UUID

import numpy as np
import PIL.Image
import pytest
import wandb
from wandb import env
from wandb.errors import UsageError
from wandb.sdk.lib import json_util
from wandb.sdk.lib.service import service_port_file
from wandb.util import get_core_path

from tests.fixtures.mock_wandb_log import MockWandbLog
from tests.fixtures.wandb_backend_spy import WandbBackendSpy


def test_log_nan_inf(wandb_backend_spy):
    with wandb.init() as run:
        run.log(
            {
                "nan": float("nan"),
                "inf": float("inf"),
                "nested": {"neg_inf": float("-inf")},
            }
        )

    with wandb_backend_spy.freeze() as snapshot:
        history = snapshot.history(run_id=run.id)

        assert len(history) == 1
        assert math.isnan(history[0]["nan"])
        assert math.isinf(history[0]["inf"])
        assert math.isinf(history[0]["nested"]["neg_inf"])
        assert history[0]["nested"]["neg_inf"] < 0


def test_log_event(wandb_backend_spy: WandbBackendSpy):
    gql = wandb_backend_spy.gql
    features = [{"name": "RUN_EVENTS", "isEnabled": True}]
    wandb_backend_spy.stub_gql(
        gql.Matcher(operation="ServerFeaturesQuery"),
        gql.Constant(content={"data": {"serverInfo": {"features": features}}}),
    )

    with wandb.init() as run:
        before_ms = time.time_ns() // 1_000_000
        run.log_event(
            "checkpoint",
            "Retrying upload",
            level="warn",
            at={"_step": 12},
            attributes={"attempt": 2},
        )
        after_ms = time.time_ns() // 1_000_000

    with wandb_backend_spy.freeze() as snapshot:
        (event,) = snapshot.run_events(run_id=run.id)

    assert UUID(event.pop("event_id")).version == 4
    assert before_ms <= event.pop("logged_at_ms") <= after_ms
    assert event == {
        "name": "checkpoint",
        "message": "Retrying upload",
        "level": "WARN",
        "step": 12,
        "attributes": {"attempt": {"type": "int64", "value": "2"}},
    }


def test_log_code(user, wandb_backend_spy):
    with wandb.init() as run:
        with open("test.py", "w") as f:
            f.write('print("test")')
        with open("big_file.h5", "w") as f:
            f.write("Not that big")
        art = run.log_code()
        assert sorted(art.manifest.entries.keys()) == ["test.py"]

    with wandb_backend_spy.freeze() as snapshot:
        config = snapshot.config(run_id=run.id)
        assert "code_path" in config["_wandb"]["value"]
        assert config["_wandb"]["value"]["code_path"] == art.name


def test_log_code_include(user):
    with wandb.init(mode="offline") as run:
        with open("test.py", "w") as f:
            f.write('print("test")')
        with open("test.cc", "w") as f:
            f.write("Not that big")

        art = run.log_code(include_fn=lambda p: p.endswith((".py", ".cc")))
        assert sorted(art.manifest.entries.keys()) == ["test.cc", "test.py"]


def test_log_code_custom_root(user):
    with wandb.init(mode="offline") as run:
        with open("test.py", "w") as f:
            f.write('print("test")')
        os.mkdir("custom")
        os.chdir("custom")
        with open("test.py", "w") as f:
            f.write('print("test")')
        art = run.log_code(root="../")
        assert sorted(art.manifest.entries.keys()) == ["custom/test.py", "test.py"]


@pytest.mark.parametrize("project_name", ["test:?", "test" * 33])
def test_invalid_project_name(user, project_name):
    with pytest.raises(UsageError) as e:
        wandb.init(project=project_name)
        assert f'Invalid project name "{project_name}"' in str(e.value)


def test_unlogged_artifact_in_config(user, test_settings):
    with wandb.init(settings=test_settings()) as run:
        artifact = wandb.Artifact("my-arti", type="dataset")
        with pytest.raises(Exception) as e_info:
            run.config.dataset = artifact
            assert (
                str(e_info.value)
                == "Cannot json encode artifact before it has been logged or in offline mode."
            )


def test_media_in_config(user, test_settings):
    pytest.importorskip("pillow")
    with wandb.init(settings=test_settings()) as run:
        with pytest.raises(ValueError):
            run.config["image"] = wandb.Image(np.random.randint(0, 255, (100, 100, 3)))


@pytest.mark.parametrize("allow_media_symlink", [True, False])
def test_media_symlink(
    tmp_path: Path,
    wandb_backend_spy: WandbBackendSpy,
    allow_media_symlink: bool,
) -> None:
    image_path = tmp_path / "source_image.png"
    PIL.Image.fromarray(np.random.randint(0, 255, (10, 10, 3), dtype=np.uint8)).save(
        image_path
    )

    run_dir = Path()
    with wandb.init(
        settings=wandb.Settings(allow_media_symlink=allow_media_symlink),
    ) as run:
        run.log({"image": wandb.Image(str(image_path))})
        run_dir = Path(run.dir)

    media_files = list(run_dir.glob("media/images/**/*.png"))
    assert len(media_files) == 1
    logged_file = media_files[0]

    if allow_media_symlink:
        assert logged_file.is_symlink() or os.path.samefile(logged_file, image_path)
    else:
        assert not logged_file.is_symlink()
        assert not os.path.samefile(logged_file, image_path)

    with wandb_backend_spy.freeze() as snapshot:
        uploaded = snapshot.uploaded_files(run_id=run.id)
        assert any(f.endswith(".png") for f in uploaded)


def test_init_with_settings(user, test_settings):
    with wandb.init(settings=wandb.Settings(x_disable_stats=True)) as run:
        assert run.settings.x_disable_stats


def test_attach_same_process(user, test_settings):
    with pytest.raises(RuntimeError) as excinfo:
        with wandb.init(settings=test_settings()) as run:
            new_run = pickle.loads(pickle.dumps(run))
            new_run.log({"a": 2})
    assert "attach in the same process is not supported" in str(excinfo.value)


def test_deprecated_feature_telemetry(wandb_backend_spy):
    with wandb.init(config_include_keys=["lol"]) as run:
        pass

    with wandb_backend_spy.freeze() as snapshot:
        telemetry = snapshot.telemetry(run_id=run.id)

        # TelemetryRecord field 10 is Deprecated,
        # whose fields 2-4 correspond to deprecated wandb.run features
        # fields 7 & 8 are deprecated wandb.init kwargs
        telemetry_deprecated = telemetry.get("10", [])
        assert 7 in telemetry_deprecated


def test_except_hook(user, test_settings):
    # Test to make sure we respect excepthooks by 3rd parties like pdb
    errs = []

    def hook(etype, val, tb):
        return errs.append(str(val))

    sys.excepthook = hook

    # We can't use raise statement in pytest context
    def raise_(exc):
        return sys.excepthook(type(exc), exc, None)

    raise_(Exception("Before wandb.init()"))

    with wandb.init(mode="offline", settings=test_settings()):
        old_stderr_write = sys.stderr.write
        stderr = []
        sys.stderr.write = stderr.append

        raise_(Exception("After wandb.init()"))

        assert errs == ["Before wandb.init()", "After wandb.init()"]

        # make sure wandb prints the traceback
        assert "".join(stderr) == "Exception: After wandb.init()\n"

        sys.stderr.write = old_stderr_write


def test_ignore_globs_wandb_files(wandb_backend_spy):
    with wandb.init(settings=dict(ignore_globs=["requirements.txt"])) as run:
        pass

    with wandb_backend_spy.freeze() as snapshot:
        uploaded_files = snapshot.uploaded_files(run_id=run.id)
        assert "requirements.txt" not in uploaded_files


def test_network_fault_graphql(wandb_backend_spy):
    gql = wandb_backend_spy.gql
    wandb_backend_spy.stub_gql(
        gql.any(),
        # Fail every other request for 50 requests.
        gql.Sequence(
            [
                gql.Constant(content={"errors": ["Server down"]}, status=500),
                None,
            ]
            * 50,
        ),
    )

    with wandb.init() as run:
        pass

    with wandb_backend_spy.freeze() as snapshot:
        uploaded_files = snapshot.uploaded_files(run_id=run.id)

        assert "wandb-metadata.json" in uploaded_files
        assert "wandb-summary.json" in uploaded_files
        assert "requirements.txt" in uploaded_files
        assert "config.yaml" in uploaded_files


def test_summary_file(wandb_backend_spy: WandbBackendSpy):
    with wandb.init() as run:
        run.log({"x": 1})
        run.define_metric("y", summary="max")
        run.log({"y": 2})
        run.summary.update({"z": 3})

    with wandb_backend_spy.freeze() as snapshot:
        summary = snapshot.summary(run_id=run.id)
        assert summary["x"] == 1
        assert summary["y"] == {"max": 2}
        assert summary["z"] == 3

        assert summary == json_util.loads(
            pathlib.Path(run.dir, "wandb-summary.json").read_text(),
        )


def test_summary_update(wandb_backend_spy):
    with wandb.init() as run:
        run.summary.update({"a": 1})

    with wandb_backend_spy.freeze() as snapshot:
        summary = snapshot.summary(run_id=run.id)
        assert summary["a"] == 1


def test_summary_from_history(wandb_backend_spy):
    with wandb.init() as run:
        run.summary.update({"a": 1})
        run.log({"a": 2})

    with wandb_backend_spy.freeze() as snapshot:
        summary = snapshot.summary(run_id=run.id)
        assert summary["a"] == 2


def test_summary_remove(wandb_backend_spy):
    with wandb.init() as run:
        run.log({"a": 2})
        del run.summary["a"]

    with wandb_backend_spy.freeze() as snapshot:
        summary = snapshot.summary(run_id=run.id)
        assert "a" not in summary


def test_summary_remove_nested(wandb_backend_spy):
    with wandb.init(allow_val_change=True) as run:
        run.log({"a": {"b": 2}})
        run.summary["a"]["c"] = 3
        del run.summary["a"]["b"]

    with wandb_backend_spy.freeze() as snapshot:
        summary = snapshot.summary(run_id=run.id)
        assert summary["a"] == {"c": 3}


@pytest.mark.parametrize(
    "method, args",
    [
        ("alert", ["test", "test"]),
        ("define_metric", ["test"]),
        ("log", [{"test": 2}]),
        ("log_code", []),
        ("mark_preempting", []),
        ("save", []),
        ("status", []),
        ("link_artifact", [wandb.Artifact("test", type="dataset"), "input"]),
        ("use_artifact", ["test"]),
        ("log_artifact", ["test"]),
        ("upsert_artifact", ["test"]),
        ("finish_artifact", ["test"]),
    ],
)
def test_error_when_using_methods_of_finished_run(user, method, args):
    run = wandb.init()
    run.finish()

    with pytest.raises(wandb.errors.UsageError):
        getattr(run, method)(*args)


@pytest.mark.parametrize(
    "attribute, value",
    [
        ("config", ["test", 2]),
        ("summary", ["test", 2]),
        ("name", "test"),
        ("notes", "test"),
        ("tags", "test"),
    ],
)
def test_error_when_using_attributes_of_finished_run(user, attribute, value):
    run = wandb.init()
    run.finish()

    with pytest.raises(wandb.errors.UsageError):
        if isinstance(value, list):
            setattr(getattr(run, attribute), *value)
        else:
            setattr(run, attribute, value)


@pytest.mark.parametrize(
    "update_finish_state",
    [True, False],
)
def test_update_finish_state(wandb_backend_spy, update_finish_state):
    with wandb.init(
        settings=wandb.Settings(x_update_finish_state=update_finish_state)
    ) as run:
        pass

    with wandb_backend_spy.freeze() as snapshot:
        assert snapshot.completed(run_id=run.id) is update_finish_state


def test_finish_timeout_raises(
    wandb_backend_spy: WandbBackendSpy,
    mock_wandb_log: MockWandbLog,
):
    settings = wandb.Settings(
        finish_timeout=0.001,
        finish_timeout_raises=True,
    )

    with pytest.raises(TimeoutError, match="Timed out finishing run"):
        with wandb.init(settings=settings) as run:
            # This should sit in the FileStream buffer until the exit record,
            # and then fail to upload because of the timeout.
            run.log({"x": 1})

    mock_wandb_log.assert_warned("Timed out finishing run.")
    with wandb_backend_spy.freeze() as snapshot:
        history = snapshot.history(run_id=run.id)
        assert len(history) == 0  # verify timeout aborts uploads


def test_finish_timeout__warns_by_default(
    wandb_backend_spy: WandbBackendSpy,
    mock_wandb_log: MockWandbLog,
):
    settings = wandb.Settings(finish_timeout=0.001)

    with wandb.init(settings=settings) as run:
        # This should sit in the FileStream buffer until the exit record,
        # and then fail to upload because of the timeout.
        run.log({"x": 1})

    mock_wandb_log.assert_warned("Timed out finishing run.")
    with wandb_backend_spy.freeze() as snapshot:
        history = snapshot.history(run_id=run.id)
        assert len(history) == 0  # verify timeout aborts uploads


def test_pin_config_keys(wandb_backend_spy: WandbBackendSpy):
    with wandb.init(config={"lr": 0.01, "links": "http://example.com"}) as run:
        run.pin_config_keys(["links", "lr"])

    with wandb_backend_spy.freeze() as snapshot:
        config = snapshot.config(run_id=run.id)
        assert config["_wandb"]["value"]["pinned_keys"] == ["links", "lr"]


def test_pin_config_keys_replaces(wandb_backend_spy: WandbBackendSpy):
    with wandb.init() as run:
        run.pin_config_keys(["key1", "key2"])
        run.pin_config_keys(["key3"])

    with wandb_backend_spy.freeze() as snapshot:
        config = snapshot.config(run_id=run.id)
        assert config["_wandb"]["value"]["pinned_keys"] == ["key3"]


def test_pin_config_keys_empty_list(wandb_backend_spy: WandbBackendSpy):
    with wandb.init() as run:
        run.pin_config_keys(["key1"])
        run.pin_config_keys([])

    with wandb_backend_spy.freeze() as snapshot:
        config = snapshot.config(run_id=run.id)
        assert config["_wandb"]["value"]["pinned_keys"] == []


def test_step__returns_the_current_step():
    with wandb.init(mode="offline") as run:
        assert run.step == 0

        run.log({"x": 1})
        assert run.step == 1

        run.log({"x": 2}, step=3)
        assert run.step == 3


def test_backup_sync_dir_callback(tmp_path, monkeypatch):
    backups = []
    callback_finished = threading.Event()

    def backup(sync_dir: Path) -> None:
        transaction_log = next(sync_dir.glob("run-*.wandb"))
        backups.append((sync_dir, transaction_log.read_bytes()))
        callback_finished.set()

    with wandb.init(
        dir=tmp_path,
        mode="offline",
        settings=wandb.Settings(backup_sync_dir_fn=backup),
    ) as run:
        run.log({"backup_callback_marker": 123})
        sync_dir = Path(run.sync_dir)
        wait_with_progress = wandb.sdk.wandb_run.wait_with_progress

        def wait_after_backup(*args, **kwargs):
            assert callback_finished.wait(timeout=5)
            return wait_with_progress(*args, **kwargs)

        monkeypatch.setattr(
            wandb.sdk.wandb_run,
            "wait_with_progress",
            wait_after_backup,
        )

    assert len(backups) == 1
    assert backups[0][0] == sync_dir
    assert b"backup_callback_marker" in backups[0][1]


def test_backup_sync_dir_waits_for_finish(tmp_path, monkeypatch):
    backups = []
    run = wandb.init(
        dir=tmp_path,
        mode="offline",
        settings=wandb.Settings(backup_sync_dir_fn=backups.append),
    )
    sync_dir = Path(run.sync_dir)
    interface = run._interface
    flush_handle = run._backup_sync_dir_handle
    assert interface is not None
    assert flush_handle is not None

    exit_handle = interface.deliver_exit(0)
    flush_handle.wait_or(timeout=10)
    assert backups == []

    monkeypatch.setattr(interface, "deliver_exit", lambda _: exit_handle)
    run.finish()
    assert backups == [sync_dir]


def test_backup_sync_dir_callback_reports_failures(tmp_path, monkeypatch):
    errors = []
    monkeypatch.setattr(wandb, "termerror", errors.append)

    def backup(sync_dir: Path) -> None:
        raise RuntimeError("backup failed")

    with wandb.init(
        dir=tmp_path,
        mode="offline",
        settings=wandb.Settings(backup_sync_dir_fn=backup),
    ):
        pass

    assert any("backup failed" in error for error in errors)


@pytest.mark.usefixtures("user")
def test_step__raises_in_shared_mode():
    with wandb.init(mode="shared") as run:
        with pytest.raises(match="Cannot read the W&B step in shared mode"):
            _ = run.step


@pytest.mark.usefixtures("user")
def test_log__no_step_in_shared_mode(wandb_backend_spy):
    with wandb.init(mode="shared") as run:
        run.log({"x": 1})

    with wandb_backend_spy.freeze() as snapshot:
        history = snapshot.history(run_id=run.id)
        assert set(history[0].keys()) == {"x", "_runtime", "_timestamp"}


@pytest.mark.skipif(sys.platform == "win32", reason="Requires POSIX SIGTERM")
def test_sigterm_shuts_down_core_with_an_unfinished_run(tmp_path, wandb_backend_spy):
    port_file = tmp_path / "core-port.txt"
    script = dedent("""\
        import os
        import signal
        import sys

        import wandb

        run = wandb.init(dir=sys.argv[1], mode="offline")
        run.log({"sigterm_marker": 123})
        assert run.summary["sigterm_marker"] == 123
        os.kill(os.getpid(), signal.SIGTERM)
        """)

    with subprocess.Popen(
        [
            get_core_path(),
            "--detached",
            "--no-observability",
            "--port-filename",
            str(port_file),
        ],
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
    ) as core:
        try:
            token = service_port_file.poll_for_token(port_file, core, timeout=20)
            client = subprocess.run(
                [sys.executable, "-c", script, str(tmp_path)],
                env={**os.environ, env.SERVICE: token.env_value},
                capture_output=True,
                text=True,
                timeout=20,
            )
            assert client.returncode == -signal.SIGTERM, client.stderr

            core.send_signal(signal.SIGTERM)
            output, _ = core.communicate(timeout=20)
        finally:
            if core.poll() is None:
                core.kill()

    # verify core handled the signal and finished the run before exiting.
    assert core.returncode == 128, output
    (log_path,) = tmp_path.glob("wandb/offline-run-*/run-*.wandb")

    replay = subprocess.run(
        ["wandb", "beta", "sync", "--live", str(log_path)],
        capture_output=True,
        text=True,
        timeout=20,
    )
    assert replay.returncode == 0, replay.stderr
    assert log_path.with_suffix(".wandb.synced").exists(), replay.stderr

    run_id = log_path.stem.removeprefix("run-")
    with wandb_backend_spy.freeze() as snapshot:
        history = snapshot.history(run_id=run_id)
        assert [row["sigterm_marker"] for row in history.values()] == [123]
        assert snapshot.completed(run_id=run_id)
        assert snapshot.exit_code(run_id=run_id) == 1
