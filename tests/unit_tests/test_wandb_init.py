import glob
import os
import stat
import tempfile
import time

import pytest
import wandb


def test_init_overrides_run_id_and_rewind_together(monkeypatch):
    monkeypatch.setenv("WANDB_RUN_ID", "old")
    settings = wandb.Settings(run_id="parent", resume_from="parent?_step=10")
    with wandb.init(mode="disabled", settings=settings) as run:
        assert run.id == run.settings.resume_from.run == "parent"


def test_init_checks_id_against_inherited_rewind(monkeypatch):
    monkeypatch.setenv("WANDB_RESUME_FROM", "parent?_step=10")
    with pytest.raises(ValueError, match="different ids"):
        wandb.init(mode="disabled", id="other")

    with wandb.init(mode="disabled") as run:
        assert run.id == "parent"


def test_rewind_uses_run_id_assigned_by_sweep(monkeypatch):
    monkeypatch.setenv("WANDB_SWEEP_ID", "sweep")
    monkeypatch.setenv("WANDB_RUN_ID", "parent")
    with wandb.init(
        mode="disabled", id="ignored", resume_from="parent?_step=10"
    ) as run:
        assert run.id == "parent"


def test_init_keyword_overrides_conflicting_settings_dict():
    with wandb.init(
        mode="disabled",
        settings={"run_id": "parent", "fork_from": "parent?_step=10"},
        id="child",
    ) as run:
        assert run.id == "child"
        assert run.settings.fork_from.run == "parent"


@pytest.mark.parametrize("resume", [False, None])
def test_init_preserves_inherited_resume(monkeypatch, tmp_path, resume):
    (tmp_path / "settings").write_text("[default]\nresume = allow\n")
    monkeypatch.setenv("WANDB_CONFIG_DIR", str(tmp_path))

    with wandb.init(mode="disabled", resume=resume) as run:
        assert run.settings.resume == "allow"

    with pytest.raises(ValueError, match="mutually exclusive"):
        wandb.init(
            mode="disabled",
            settings=wandb.Settings(resume=resume),
            fork_from="parent?_step=10",
        )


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
