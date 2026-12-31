"""Tests for recording the Transformers trainer class that started a run."""

from __future__ import annotations

import sys
import types
from unittest import mock

import pytest
from wandb.sdk.lib import trainer_info


def _make_class(name: str, module: str, *bases: type) -> type:
    return type(name, bases or (object,), {"__module__": module})


@pytest.fixture
def fake_libraries(monkeypatch):
    """Install stand-ins for `transformers` and `trl` in sys.modules.

    The call flow mirrors Transformers: `Trainer.train()` runs the callback,
    which labels the run while the trainer is up the stack.
    """
    trainer_base = _make_class("Trainer", "transformers.trainer")

    def train(self, on_train_begin):
        return self._inner_training_loop(on_train_begin)

    def _inner_training_loop(self, on_train_begin):
        return on_train_begin()

    trainer_base.train = train
    trainer_base._inner_training_loop = _inner_training_loop

    transformers = types.ModuleType("transformers")
    transformers.Trainer = trainer_base
    transformers.__version__ = "5.24.1"

    trl = types.ModuleType("trl")
    trl.__version__ = "1.19.0"
    base = _make_class("_BaseTrainer", "trl.trainer.base_trainer", trainer_base)
    trl.GRPOTrainer = _make_class("GRPOTrainer", "trl.trainer.grpo_trainer", base)

    monkeypatch.setitem(sys.modules, "transformers", transformers)
    monkeypatch.setitem(sys.modules, "trl", trl)
    return types.SimpleNamespace(transformers=transformers, trl=trl)


def _describe_during_training(trainer):
    # A few frames below `Trainer.train`, like `WandbCallback.setup`.
    def wandb_callback_setup():
        return trainer_info.describe_trainer_on_stack()

    return trainer.train(wandb_callback_setup)


def test_records_the_class_chain_with_packages_and_versions(fake_libraries):
    trainer = fake_libraries.trl.GRPOTrainer()

    assert _describe_during_training(trainer) == {
        "classes": ["GRPOTrainer", "_BaseTrainer", "Trainer"],
        "modules": ["trl", "trl", "transformers"],
        "versions": {"trl": "1.19.0", "transformers": "5.24.1"},
    }


def test_records_a_user_subclass_ahead_of_the_library_classes(fake_libraries):
    my_trainer = _make_class(
        "MyTrainer", "my_project.train", fake_libraries.trl.GRPOTrainer
    )

    info = _describe_during_training(my_trainer())

    assert info is not None
    assert info["classes"] == ["MyTrainer", "GRPOTrainer", "_BaseTrainer", "Trainer"]
    assert info["modules"] == ["my_project", "trl", "trl", "transformers"]
    # A package without a version string is left out of `versions`.
    assert "my_project" not in info["versions"]


def test_records_a_plain_transformers_trainer(fake_libraries):
    info = _describe_during_training(fake_libraries.transformers.Trainer())

    assert info == {
        "classes": ["Trainer"],
        "modules": ["transformers"],
        "versions": {"transformers": "5.24.1"},
    }


def test_no_trainer_on_the_stack(fake_libraries):
    assert trainer_info.describe_trainer_on_stack() is None


def test_does_nothing_when_transformers_is_not_imported(monkeypatch):
    monkeypatch.delitem(sys.modules, "transformers", raising=False)

    assert trainer_info.describe_trainer_on_stack() is None


def test_label_records_the_trainer(fake_libraries, mock_run):
    run = mock_run()
    trainer = fake_libraries.trl.GRPOTrainer()

    with mock.patch.object(run, "_set_config_wandb") as set_config_wandb:
        trainer.train(lambda: run._label(code="transformers_trainer"))

    set_config_wandb.assert_called_once_with(
        "trainer",
        {
            "classes": ["GRPOTrainer", "_BaseTrainer", "Trainer"],
            "modules": ["trl", "trl", "transformers"],
            "versions": {"trl": "1.19.0", "transformers": "5.24.1"},
        },
    )


def test_label_skips_other_codes(fake_libraries, mock_run):
    run = mock_run()
    trainer = fake_libraries.trl.GRPOTrainer()

    with mock.patch.object(run, "_set_config_wandb") as set_config_wandb:
        trainer.train(lambda: run._label(code="some_other_integration"))

    set_config_wandb.assert_not_called()


def test_label_disable_turns_recording_off(fake_libraries, mock_run):
    run = mock_run(settings={"label_disable": True})
    trainer = fake_libraries.trl.GRPOTrainer()

    with mock.patch.object(run, "_set_config_wandb") as set_config_wandb:
        trainer.train(lambda: run._label(code="transformers_trainer"))

    set_config_wandb.assert_not_called()


def test_errors_never_reach_the_caller(fake_libraries, mock_run):
    run = mock_run()
    trainer = fake_libraries.trl.GRPOTrainer()

    with (
        mock.patch.object(
            trainer_info, "find_trainer_on_stack", side_effect=RuntimeError
        ),
        mock.patch.object(run, "_set_config_wandb") as set_config_wandb,
    ):
        trainer.train(lambda: run._label(code="transformers_trainer"))

    set_config_wandb.assert_not_called()
