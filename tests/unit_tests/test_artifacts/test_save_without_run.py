from __future__ import annotations

from unittest.mock import MagicMock

import pytest
import wandb
from pytest_mock import MockerFixture
from wandb.apis.public import Api
from wandb.sdk.artifacts.artifact_state import ArtifactState


@pytest.fixture
def run_less_save(mocker: MockerFixture) -> MagicMock:
    mocker.patch.object(Api, "__init__", return_value=None)
    return mocker.patch.object(Api, "_save_artifact_without_run", autospec=True)


@pytest.fixture
def active_run(mocker: MockerFixture) -> MagicMock:
    run = MagicMock()
    singleton = mocker.patch("wandb.sdk.artifacts.artifact.wandb_setup.singleton")
    singleton.return_value.most_recent_active_run = run
    return run


def test_without_run_ignores_the_active_run(run_less_save, active_run):
    art = wandb.Artifact("data", "dataset")

    art.save(project="llm", without_run=True)

    active_run.log_artifact.assert_not_called()
    run_less_save.assert_called_once()
    assert run_less_save.call_args.args[1] is art
    assert run_less_save.call_args.kwargs["project"] == "llm"


def test_without_run_opens_no_auto_run(mocker: MockerFixture, run_less_save):
    init = mocker.patch("wandb.init")
    singleton = mocker.patch("wandb.sdk.artifacts.artifact.wandb_setup.singleton")
    singleton.return_value.most_recent_active_run = None

    wandb.Artifact("data", "dataset").save(without_run=True)

    init.assert_not_called()
    run_less_save.assert_called_once()


def test_without_run_keeps_the_drafts_client(run_less_save):
    art = wandb.Artifact("data", "dataset")
    client = MagicMock()
    art._service_api = client

    art.save(without_run=True)

    api = run_less_save.call_args.args[0]
    assert api._service_api is client


def test_without_run_rejects_settings(run_less_save):
    art = wandb.Artifact("data", "dataset")

    with pytest.raises(ValueError, match="settings"):
        art.save(settings=wandb.Settings(), without_run=True)

    run_less_save.assert_not_called()


def test_without_run_on_a_saved_artifact_updates_it(
    mocker: MockerFixture, run_less_save
):
    art = wandb.Artifact("data", "dataset")
    art._state = ArtifactState.COMMITTED
    update = mocker.patch.object(art, "_update")

    art.save(without_run=True)

    update.assert_called_once_with()
    run_less_save.assert_not_called()
