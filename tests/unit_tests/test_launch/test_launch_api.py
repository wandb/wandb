import asyncio
import json
import threading
from types import SimpleNamespace
from unittest.mock import AsyncMock, MagicMock

import pytest
from wandb.errors import CommError
from wandb.proto.wandb_api_pb2 import ApiErrorResponse, ApiResponse, GraphQLResponse
from wandb.sdk.lib.asyncio_manager import AsyncioManager
from wandb.sdk.lib.service.service_connection import WandbApiFailedError


def test_push_to_run_queue_by_name(test_api):
    mock_run_spec = {"test-key": "test-value"}
    mock_gql_response = {"pushToRunQueueByName": {"runSpec": json.dumps(mock_run_spec)}}
    test_api._service_api.execute_graphql = MagicMock(return_value=mock_gql_response)

    push_kwargs = {
        "entity": "test-entity",
        "project": "test-project",
        "queue_name": "test-queue",
        "run_spec": "{}",
        "template_variables": None,
        "priority": 2,
    }

    resp = test_api.push_to_run_queue_by_name(**push_kwargs)

    assert resp == {"runSpec": mock_run_spec}
    call_args = test_api._service_api.execute_graphql.call_args[0]
    assert "$priority: Int" in call_args[0]
    assert "priority: $priority" in call_args[0]
    assert call_args[1] == {
        "entityName": "test-entity",
        "projectName": "test-project",
        "queueName": "test-queue",
        "runSpec": "{}",
        "priority": 2,
    }


def test_get_run_state_invalid_kwargs(test_api):
    test_api._service_api.execute_graphql = lambda *args, **kwargs: {}

    with pytest.raises(CommError, match="Error fetching run state"):
        test_api.get_run_state("test_entity", None, "test_run")


@pytest.fixture
def status_api(mocker, test_api):
    asyncer = AsyncioManager()
    asyncer.start()
    mocker.patch(
        "wandb.sdk.launch.api.wandb_setup.singleton"
    ).return_value.asyncer = asyncer
    mocker.patch.object(test_api._service_api, "_get_api_session")
    try:
        yield test_api
    finally:
        asyncer.join()


async def test_async_status_request_returns_response(mocker, status_api):
    wait = AsyncMock(
        return_value=ApiResponse(
            graphql_response=GraphQLResponse(
                data_json='{"launchAgent": {"stopPolling": false}}'
            )
        )
    )
    send = mocker.patch.object(
        status_api._service_api,
        "send_api_request_async",
        new_callable=AsyncMock,
        return_value=SimpleNamespace(wait_async=wait),
    )

    assert await status_api.get_launch_agent_async("agent-id") == {"stopPolling": False}

    request = send.await_args.args[0]
    assert "query LaunchAgent(" in request.graphql_request.query
    assert json.loads(request.graphql_request.variables_json) == {"agentId": "agent-id"}
    wait.assert_awaited_once_with(timeout=status_api._timeout)


@pytest.mark.parametrize("status", [0, 401, 503])
async def test_async_status_request_preserves_service_error(mocker, status_api, status):
    response = ApiErrorResponse(message="request failed", http_status=status)
    mocker.patch.object(
        status_api._service_api,
        "send_api_request_async",
        new_callable=AsyncMock,
        return_value=SimpleNamespace(
            wait_async=AsyncMock(return_value=ApiResponse(api_error_response=response))
        ),
    )

    with pytest.raises(WandbApiFailedError) as raised:
        await status_api.get_launch_agent_async("agent-id")

    assert raised.value.response == response


async def test_async_status_timeout_preserves_cause(mocker, status_api):
    timeout = TimeoutError("service wait timed out")
    mocker.patch.object(
        status_api._service_api,
        "send_api_request_async",
        new_callable=AsyncMock,
        return_value=SimpleNamespace(wait_async=AsyncMock(side_effect=timeout)),
    )

    with pytest.raises(WandbApiFailedError) as raised:
        await status_api.get_launch_agent_async("agent-id")

    assert raised.value.__cause__ is timeout


async def test_async_status_cancellation_reaches_service_wait(mocker, status_api):
    started = threading.Event()
    cancelled = threading.Event()

    async def wait_async(*, timeout):
        started.set()
        try:
            await asyncio.Event().wait()
        finally:
            cancelled.set()

    mocker.patch.object(
        status_api._service_api,
        "send_api_request_async",
        new_callable=AsyncMock,
        return_value=SimpleNamespace(wait_async=wait_async),
    )
    task = asyncio.create_task(status_api.get_launch_agent_async("agent-id"))
    while not started.is_set():
        await asyncio.sleep(0)
    task.cancel()
    with pytest.raises(asyncio.CancelledError):
        await task
    while not cancelled.is_set():
        await asyncio.sleep(0)


async def test_async_status_cancelled_before_sdk_task_starts(mocker, status_api):
    callbacks = []
    mocker.patch(
        "wandb.sdk.launch.api.wandb_setup.singleton"
    ).return_value.asyncer.run_soon.side_effect = callbacks.append
    read = mocker.patch.object(status_api, "_read_launch_agent", new_callable=AsyncMock)
    task = asyncio.create_task(status_api.get_launch_agent_async("agent-id"))
    await asyncio.sleep(0)
    task.cancel()
    with pytest.raises(asyncio.CancelledError):
        await task
    await callbacks[0]()

    read.assert_not_awaited()
