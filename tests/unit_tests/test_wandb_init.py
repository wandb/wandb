import glob
import os
import stat
import tempfile
import time

import pytest
import wandb


def test_no_root_dir_access__uses_temp_dir(tmp_path, monkeypatch):
    temp_dir = tempfile.gettempdir()
    root_dir = tmp_path / "create_dir_test"
    os.makedirs(root_dir, exist_ok=True)

    monkeypatch.setattr(
        os,
        "access",
        lambda path, mode: (
            not (mode == (os.R_OK | os.W_OK) and str(path) == str(root_dir))
        ),
    )

    with wandb.init(dir=root_dir, mode="offline") as run:
        run.log({"test": 1})

    assert run.settings.root_dir == temp_dir


def test_no_temp_dir_access__throws_error(monkeypatch):
    monkeypatch.setattr(os, "access", lambda path, mode: False)

    temp_dir = tempfile.gettempdir()
    monkeypatch.setattr(
        os,
        "access",
        lambda path, mode: (
            not (mode == (os.R_OK | os.W_OK) and str(path) == str(temp_dir))
        ),
    )

    with pytest.raises(ValueError):
        with wandb.init(dir=temp_dir, mode="offline") as run:
            run.log({"test": 1})


def test_makedirs_raises_oserror__uses_temp_dir(tmp_path, monkeypatch):
    tmp_file = tmp_path / "test.txt"
    tmp_file.touch()

    with wandb.init(dir=str(tmp_file / "dir2"), mode="offline") as run:
        run.log({"test": 1})

    assert run.settings.root_dir == tempfile.gettempdir()


@pytest.mark.parametrize("resume", ["must", "never", "allow", "auto"])
def test_offline_resume_valid(resume):
    with wandb.init(
        mode="offline", id=f"offline-resume-valid-{resume}", resume=resume
    ) as run:
        run.log({"test": 2})
    assert run.settings.resume == resume


def test_avoids_sync_dir_conflict(mocker):
    # Make the run start time the same for all runs.
    mocker.patch("time.time", return_value=123)

    with wandb.init(mode="offline", id="sync-dir-test") as run1:
        pass
    with wandb.init(mode="offline", id="sync-dir-test") as run2:
        pass
    with wandb.init(mode="offline", id="sync-dir-test") as run3:
        pass

    assert run2.sync_dir == run1.sync_dir + "-1"
    assert run3.sync_dir == run1.sync_dir + "-2"


def test_offline_init_fails_if_transaction_log_exists(tmp_path, monkeypatch):
    # A concurrent run can create the file after we select the sync directory.
    occupied = tmp_path / "run-collision.wandb"
    occupied.write_bytes(b"other run")

    with monkeypatch.context() as patch:
        patch.setattr(wandb.Settings, "sync_file", str(occupied))
        with pytest.raises(match="could not open transaction log"):
            wandb.init(mode="offline", id="collision")

    assert occupied.read_bytes() == b"other run"
    # Failed initialization must release the run ID for a retry.
    with wandb.init(mode="offline", id="collision") as run:
        run.log({"test": 1})


def test_init_with_previous_run_config():
    with wandb.init(mode="offline", config={"lr": 0.1}) as prev:
        pass

    with wandb.init(mode="offline", config=prev.config) as run:
        assert set(run.config._as_dict()) - {"_wandb"} == {"lr"}
        assert run.config.lr == 0.1


def test_config_update_with_previous_run_config():
    with wandb.init(mode="offline", config={"lr": 0.1}) as prev:
        pass

    with wandb.init(mode="offline") as run:
        run.config.update(prev.config)
        assert set(run.config._as_dict()) - {"_wandb"} == {"lr"}
        assert run.config.lr == 0.1


def test_temp_dir_cleanup_on_exit(tmp_path, monkeypatch):
    isolated_temp = tmp_path / "temp"
    isolated_temp.mkdir()
    monkeypatch.setenv("TMPDIR", str(isolated_temp))
    monkeypatch.setenv("TEMP", str(isolated_temp))
    monkeypatch.setenv("TMP", str(isolated_temp))
    monkeypatch.setattr(tempfile, "tempdir", str(isolated_temp))

    def list_paths():
        t = str(isolated_temp)
        pats = sorted(glob.glob(os.path.join(t, "wandb*")))
        out = []
        for p in pats:
            try:
                st = os.lstat(p)
                kind = (
                    "socket"
                    if stat.S_ISSOCK(st.st_mode)
                    else (
                        "dir"
                        if stat.S_ISDIR(st.st_mode)
                        else ("file" if stat.S_ISREG(st.st_mode) else "other")
                    )
                )
                out.append({"path": p, "kind": kind, "size": st.st_size})
            except FileNotFoundError:
                pass
        return out

    before = list_paths()

    run = wandb.init(
        id="temp-dir-cleanup-test",
        mode="offline",
        tags=["repro", "temp-sock", "cleanup", "offline"],
        config={"seed": 0},
    )
    run.log({"step": 0})
    run.finish()
    wandb.teardown()
    time.sleep(0.2)

    after = list_paths()

    new_items = [it for it in after if it not in before]
    assert len(new_items) == 0, (
        f"New items detected in temp directory after run.finish() and wandb.teardown(): {[f['path'] for f in new_items]}."
    )


def test_attach_inherits_history_value_encoding(tmp_path, monkeypatch):
    (tmp_path / "settings").write_text(
        "[default]\nx_history_value_encoding_json = false\n"
    )
    monkeypatch.setenv("WANDB_CONFIG_DIR", str(tmp_path))
    wandb.teardown()
    try:
        with wandb.init(
            mode="offline",
            dir=str(tmp_path),
            settings={"x_history_value_encoding_typed": True},
        ) as run:
            attached = wandb._attach(attach_id=run.id)
            assert attached is not None
            assert attached.settings.x_history_value_encoding_json is False
            assert attached.settings.x_history_value_encoding_typed is True
    finally:
        wandb.teardown()
