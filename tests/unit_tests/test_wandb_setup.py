import pytest
import wandb
from wandb.analytics.opentelemetry import opentelemetry_proxy
from wandb.errors import WandbCoreNotAvailableError
from wandb.sdk.lib.service import service_process


@pytest.mark.timeout(10)
def test_setup__service_fails_to_start__raises(monkeypatch):
    def get_core_path():
        raise WandbCoreNotAvailableError("wandb-core not found")

    monkeypatch.setenv("WANDB_MODE", "offline")
    monkeypatch.setattr(service_process, "get_core_path", get_core_path)
    monkeypatch.setattr(opentelemetry_proxy, "_singleton_telemetry_proxy", None)

    with pytest.raises(WandbCoreNotAvailableError):
        wandb.setup()
