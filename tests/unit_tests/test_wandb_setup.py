import pytest
import wandb
from wandb.analytics.opentelemetry import opentelemetry_proxy
from wandb.errors import WandbCoreNotAvailableError
from wandb.sdk.lib.service import service_process


def test_setup_validates_after_applying_overrides(monkeypatch):
    monkeypatch.setenv("WANDB_MODE", "disabled")
    monkeypatch.setenv("WANDB_RUN_ID", "old")
    monkeypatch.setenv("WANDB_RESUME_FROM", "parent?_step=10")

    with pytest.raises(ValueError, match="different ids"):
        wandb.setup()

    session = wandb.setup(settings=wandb.Settings(run_id="parent"))
    assert session.settings.run_id == "parent"
    with pytest.raises(ValueError, match="different ids"):
        wandb.setup(settings=wandb.Settings(run_id="other"))
    assert session.settings.run_id == "parent"


@pytest.mark.timeout(10)
def test_setup__service_fails_to_start__raises(monkeypatch):
    def get_core_path():
        raise WandbCoreNotAvailableError("wandb-core not found")

    monkeypatch.setenv("WANDB_MODE", "offline")
    monkeypatch.setattr(service_process, "get_core_path", get_core_path)
    monkeypatch.setattr(opentelemetry_proxy, "_singleton_telemetry_proxy", None)

    with pytest.raises(WandbCoreNotAvailableError):
        wandb.setup()
