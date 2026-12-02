from types import SimpleNamespace

import lightgbm
import numpy as np
import pytest
import wandb
from wandb.integration.lightgbm import wandb_callback


def test_lightgbm_cv_logs_builtin_and_custom_metrics(monkeypatch):
    dataset = lightgbm.Dataset(np.arange(36).reshape(12, 3), label=np.arange(12))
    logged = []

    def metric(predictions, dataset):
        return "mean absolute error", 1.0, False

    with wandb.init(mode="disabled"), monkeypatch.context() as scoped_patch:
        scoped_patch.setattr(
            wandb, "log", lambda values, **kwargs: logged.append(values)
        )
        lightgbm.cv(
            {
                "objective": "regression",
                "metric": "l2",
                "verbosity": -1,
                "num_threads": 1,
                "min_data_in_leaf": 2,
            },
            dataset,
            nfold=2,
            stratified=False,
            num_boost_round=1,
            feval=metric,
            callbacks=[wandb_callback()],
        )

    assert any("valid_l2-mean" in values for values in logged)
    assert {
        "valid_mean absolute error-mean": 1.0,
        "valid_mean absolute error-stdv": 0.0,
    } in logged


@pytest.mark.parametrize(
    ("encoded_name", "expected"),
    [("l2", "valid_l2"), ("train mean absolute error", "train_mean absolute error")],
)
def test_lightgbm_cv_logs_legacy_aggregate_names(monkeypatch, encoded_name, expected):
    env = SimpleNamespace(
        iteration=1,
        begin_iteration=0,
        evaluation_result_list=[("cv_agg", encoded_name, 1.0, False, 0.0)],
    )
    logged = []
    monkeypatch.setattr(wandb, "log", lambda values, **kwargs: logged.append(values))

    wandb_callback()(env)

    assert {f"{expected}-mean": 1.0, f"{expected}-stdv": 0.0} in logged
