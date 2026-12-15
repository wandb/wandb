import json
from unittest.mock import Mock

import pytest
from wandb.apis.public.sweeps import (
    Sweep,
    _agent_heartbeat,
    _set_sweep_state,
    _sweep_with_runs,
    _upsert_sweep,
)
from wandb.errors import CommError, UnsupportedError, UsageError
from wandb.proto import wandb_api_pb2 as apb
from wandb.proto import wandb_internal_pb2 as pb
from wandb.sdk.lib.service.service_connection import WandbApiFailedError
from wandb.sdk.sweeps import SweepNotFoundError


def _make_sweep(
    mocker, *, feature_enabled: bool = True, graphql_response=None
) -> Sweep:
    """Build a Sweep backed by a mocked service API.

    Passing ``attrs`` keeps the constructor from issuing a load() query.
    """
    service_api = mocker.MagicMock()
    service_api.feature_enabled.return_value = feature_enabled
    if graphql_response is not None:
        service_api.execute_graphql.return_value = graphql_response
    sweep = Sweep(
        service_api=service_api,
        entity="entity",
        project="project",
        sweep_id="sweep-name",
        attrs={
            "id": "sweep-node-id",
            "name": "sweep-name",
            "config": "method: grid\n",
        },
    )
    return sweep


@pytest.mark.parametrize(
    "method, current, requested, returned",
    [
        ("pause", "RUNNING", "PAUSED", "PAUSED"),
        ("resume", "PAUSED", "RUNNING", "RUNNING"),
        ("resume", "FINISHED", "RUNNING", "RUNNING"),
        ("stop", "RUNNING", "FINISHED", "STOPPING"),
        ("cancel", "PENDING", "CANCELED", "CANCELED"),
    ],
)
def test_sweep_controls(mocker, method, current, requested, returned):
    sweep = _make_sweep(mocker)
    sweep._attrs["state"] = "FINISHED"  # The server has a newer state.
    execute = sweep._service_api.execute_graphql
    execute.side_effect = [
        {"project": {"sweep": {"id": "sweep-node-id", "state": current}}},
        {"upsertSweep": {"sweep": {"state": returned}}},
    ]

    getattr(sweep, method)()

    lookup, update = execute.call_args_list
    assert "runs" not in lookup.args[0]
    assert lookup.kwargs["variables"] == {
        "entity": "entity",
        "project": "project",
        "sweep": "sweep-name",
    }
    assert "upsertSweep" in update.args[0]
    assert update.kwargs["variables"] == {
        "entityName": "entity",
        "projectName": "project",
        "id": "sweep-node-id",
        "state": requested,
    }
    assert sweep.state == returned


@pytest.mark.parametrize(
    "method, current, message",
    [
        ("pause", "PENDING", "Cannot pause pending sweep"),
        ("stop", "FINISHED", "Sweep already finished"),
        ("cancel", "CANCELED", "Sweep already canceled"),
    ],
)
def test_sweep_controls_reject_invalid_transitions(mocker, method, current, message):
    sweep = _make_sweep(
        mocker,
        graphql_response={"project": {"sweep": {"id": "node-id", "state": current}}},
    )
    sweep._attrs["state"] = "RUNNING"

    with pytest.raises(UsageError, match=message):
        getattr(sweep, method)()

    sweep._service_api.execute_graphql.assert_called_once()


def test_sweep_control_failure_preserves_state(mocker):
    sweep = _make_sweep(mocker)
    sweep._attrs["state"] = "RUNNING"
    sweep._service_api.execute_graphql.side_effect = [
        {"project": {"sweep": {"id": "node-id", "state": "RUNNING"}}},
        WandbApiFailedError("Permission denied"),
    ]

    with pytest.raises(CommError, match="Permission denied"):
        sweep.cancel()

    assert sweep.state == "RUNNING"


def test_set_sweep_state_uses_api_defaults(mocker):
    api = mocker.Mock()
    api.settings = {"entity": "default-entity", "project": "default-project"}
    execute = api._service_api.execute_graphql
    execute.side_effect = [
        {"project": {"sweep": {"id": "node-id", "state": "RUNNING"}}},
        {"upsertSweep": {"sweep": {"state": "PAUSED"}}},
    ]

    _set_sweep_state(api, "sweep-name", "PAUSED")

    lookup, update = execute.call_args_list
    assert lookup.kwargs["variables"] == {**api.settings, "sweep": "sweep-name"}
    assert update.kwargs["variables"] == {
        "entityName": "default-entity",
        "projectName": "default-project",
        "id": "node-id",
        "state": "PAUSED",
    }


def test_enqueue_run_sends_correct_mutation(mocker):
    """enqueue_run issues the enqueueSweepRun mutation and returns the run id."""
    sweep = _make_sweep(
        mocker,
        feature_enabled=True,
        graphql_response={
            "enqueueSweepRun": {"id": "run-node-id", "runQueueItemId": "rqi-1"}
        },
    )

    config = {
        "learning_rate": {"value": 0.1},
        "batch_size": {"value": 32},
        "model": {"value": {"lr": 0.5, "layers": 4}},
    }
    run_id = sweep.enqueue_run(config, display_name="my-run")

    assert run_id == "run-node-id"

    sweep._service_api.feature_enabled.assert_called_once_with(
        pb.ServerFeature.SWEEPS_LOCAL_SCHEDULER
    )
    sweep._service_api.execute_graphql.assert_called_once()

    call = sweep._service_api.execute_graphql.call_args
    mutation = call.args[0]
    variables = call.kwargs["variables"]

    # The mutation targets the new endpoint and identifies the sweep by id.
    assert "enqueueSweepRun" in mutation
    assert "$id: ID!" in mutation
    # The sweep is identified by its global node id, not its short name.
    assert variables == {
        "id": "sweep-node-id",
        "config": json.dumps(config),
        "displayName": "my-run",
    }


def test_enqueue_run_defaults_display_name_to_none(mocker):
    """display_name is optional and defaults to None in the request variables."""
    sweep = _make_sweep(
        mocker,
        feature_enabled=True,
        graphql_response={
            "enqueueSweepRun": {"id": "run-node-id", "runQueueItemId": None}
        },
    )

    sweep.enqueue_run({"lr": {"value": 0.1}})

    variables = sweep._service_api.execute_graphql.call_args.kwargs["variables"]
    assert variables["displayName"] is None
    assert variables["id"] == "sweep-node-id"
    assert variables["config"] == json.dumps({"lr": {"value": 0.1}})


def test_enqueue_run_raises_when_feature_unsupported(mocker):
    """Without the SWEEPS_LOCAL_SCHEDULER feature, enqueue_run raises and no
    mutation is sent."""
    sweep = _make_sweep(mocker, feature_enabled=False)

    with pytest.raises(UnsupportedError, match="not supported on this wandb server"):
        sweep.enqueue_run({"lr": {"value": 0.1}})

    sweep._service_api.execute_graphql.assert_not_called()


def _api_failing_with(http_status: int) -> Mock:
    api = Mock()
    response = apb.ApiErrorResponse(message="error", http_status=http_status)
    api._service_api.execute_graphql.side_effect = WandbApiFailedError(
        response.message, response
    )
    return api


def test_agent_heartbeat_with_no_agent_id_fails():
    with pytest.raises(ValueError):
        _agent_heartbeat(Mock(), None, {}, {})


def test_agent_heartbeat_raises_sweep_not_found_on_404():
    with pytest.raises(SweepNotFoundError):
        _agent_heartbeat(_api_failing_with(404), "test-agent-id", {}, {})


def test_agent_heartbeat_returns_empty_on_non_404_error():
    assert _agent_heartbeat(_api_failing_with(500), "test-agent-id", {}, {}) == []


def test_upsert_sweep():
    api = Mock()
    api.settings = {"entity": None, "project": None}
    api._service_api.execute_graphql.return_value = {
        "upsertSweep": {"sweep": {"name": "test-sweep"}}
    }
    sweep_config = {
        "job": "fake-job:v1",
        "method": "bayes",
        "metric": {"name": "loss_metric", "goal": "minimize"},
        "parameters": {
            "epochs": {"value": 1},
            "increment": {"values": [0.1, 0.2, 0.3]},
        },
    }

    sweep, warnings = _upsert_sweep(
        api, sweep_config, prior_runs=["abc", "def"], display_name="test-display-name"
    )

    assert (sweep, warnings) == ({"name": "test-sweep"}, [])
    (mutation,), kwargs = api._service_api.execute_graphql.call_args
    assert "$priorRunsFilters: JSONString" in mutation
    assert "priorRunsFilters: $priorRunsFilters" in mutation
    assert (
        kwargs["variables"]["priorRunsFilters"]
        == '{"$or": [{"name": "abc"}, {"name": "def"}]}'
    )
    assert "$displayName: String" in mutation
    assert "displayName: $displayName" in mutation
    assert kwargs["variables"]["displayName"] == "test-display-name"


def test_upsert_sweep_does_not_drop_launch_scheduler_on_errors():
    api = Mock()
    api.settings = {"entity": None, "project": None}
    api._service_api.execute_graphql.side_effect = WandbApiFailedError(
        "could not find launch queue project"
    )

    with pytest.raises(CommError):
        _upsert_sweep(api, {"method": "grid", "parameters": {}}, launch_scheduler="{}")

    assert api._service_api.execute_graphql.call_count == 2


def test_created_sweep_can_be_read_with_same_api(monkeypatch):
    monkeypatch.delenv("WANDB_ENTITY", raising=False)
    monkeypatch.delenv("WANDB_PROJECT", raising=False)
    api = Mock()
    api.settings = {"entity": None, "project": None}
    api._service_api.execute_graphql.side_effect = [
        {
            "upsertSweep": {
                "sweep": {
                    "name": "test-sweep",
                    "project": {
                        "name": "uncategorized",
                        "entity": {"name": "test-entity"},
                    },
                }
            }
        },
        {"project": {"sweep": {"runs": {"edges": []}}}},
    ]

    sweep, _ = _upsert_sweep(api, {"method": "grid", "parameters": {}})
    _sweep_with_runs(api, sweep["name"], "{}")

    assert api._service_api.execute_graphql.call_args.kwargs["variables"] == {
        "entity": "test-entity",
        "project": "uncategorized",
        "sweep": "test-sweep",
        "specs": "{}",
    }
