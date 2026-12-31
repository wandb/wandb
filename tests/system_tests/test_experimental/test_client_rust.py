import os
import subprocess
from pathlib import Path

import pytest
from wandb.util import get_core_path

_CRATE = Path(__file__).resolve().parents[3] / "experimental" / "rust-sdk"


@pytest.mark.timeout(300)
def test_rust_offline():
    subprocess.run(
        [
            "cargo",
            "test",
            "--locked",
            "--no-default-features",
            "--test",
            "offline",
            "--",
            "--ignored",
        ],
        cwd=_CRATE,
        env={**os.environ, "WANDB_CORE_PATH": get_core_path()},
        check=True,
    )


@pytest.mark.timeout(300)
def test_client_rust(wandb_backend_spy, tmp_path):
    subprocess.run(
        ["cargo", "run", "--locked", "--no-default-features", "--example", "basic"],
        cwd=_CRATE,
        env={
            **os.environ,
            "WANDB_CORE_PATH": get_core_path(),
            "WANDB_MODE": "online",
            "WANDB_DIR": str(tmp_path),
        },
        check=True,
    )

    with wandb_backend_spy.freeze() as snapshot:
        (run_id,) = snapshot.run_ids()

        config = snapshot.config(run_id=run_id)
        assert config["batch_size"]["value"] == 64
        assert config["learning_rate"]["value"] == 3e-4

        history = snapshot.history(run_id=run_id)
        assert len(history) == 4
        for step in range(4):
            assert history[step]["_step"] == step
            assert history[step]["_timestamp"] > 0
            assert history[step]["loss"] == pytest.approx(1 / (step + 1))

        summary = snapshot.summary(run_id=run_id)
        assert summary["best_recall"] == 0.875
        assert summary["loss"] == 0.25
        assert set(snapshot.tags(run_id=run_id)) == {"rust", "example"}
        assert snapshot.exit_code(run_id=run_id) == 0
