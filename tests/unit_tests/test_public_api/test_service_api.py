from types import SimpleNamespace
from typing import Any
from unittest.mock import AsyncMock

import pytest
from wandb.apis.public.service_api import ServiceApi
from wandb.proto import wandb_api_pb2 as apb
from wandb.sdk.lib.service.service_connection import WandbApiFailedError
from wandb.sdk.wandb_settings import Settings


def test_execute_graphql_sends_query_unchanged_and_timeout():
    api = ServiceApi(Settings())
    sent: dict[str, Any] = {}

    def send_api_request(
        request: apb.ApiRequest,
        timeout: float | None = None,
    ) -> apb.ApiResponse:
        sent["request"] = request
        sent["timeout"] = timeout
        return apb.ApiResponse(
            graphql_response=apb.GraphQLResponse(data_json='{"ok": true}')
        )

    api.send_api_request = send_api_request

    query = "#graphql\nquery Viewer { viewer { id } }"
    result = api.execute_graphql(query, {"x": 1}, timeout=3)

    assert result == {"ok": True}
    assert sent["timeout"] == 3
    assert sent["request"].graphql_request.query == query
    assert sent["request"].graphql_request.variables_json == '{"x": 1}'


def test_execute_graphql_propagates_core_api_error_response():
    api = ServiceApi(Settings())
    error_response = apb.ApiErrorResponse(message="server unavailable")

    def send_api_request(
        request: apb.ApiRequest,
        timeout: float | None = None,
    ) -> apb.ApiResponse:
        raise WandbApiFailedError(error_response.message, error_response)

    api.send_api_request = send_api_request

    with pytest.raises(WandbApiFailedError, match="server unavailable") as exc_info:
        api.execute_graphql("query Viewer { viewer { id } }")

    assert exc_info.value.response is error_response


@pytest.mark.parametrize("timeout", [None, 3])
async def test_execute_graphql_async_sends_query_and_timeout(mocker, timeout):
    api = ServiceApi(Settings(), timeout=19)
    send = AsyncMock(
        return_value=apb.ApiResponse(
            graphql_response=apb.GraphQLResponse(data_json='{"ok": true}')
        )
    )
    mocker.patch.object(
        api,
        "_get_api_session",
        return_value=SimpleNamespace(
            api_id="test-session",
            connection=SimpleNamespace(api_request_and_wait_async=send),
        ),
    )

    assert await api.execute_graphql_async(
        "query Viewer { viewer { id } }", {"x": 1}, timeout=timeout
    ) == {"ok": True}

    request = send.await_args.args[0]
    assert request.api_id == "test-session"
    assert request.graphql_request.query == "query Viewer { viewer { id } }"
    assert request.graphql_request.variables_json == '{"x": 1}'
    assert send.await_args.kwargs["timeout"] == (19 if timeout is None else timeout)


async def test_execute_graphql_async_preserves_service_error(mocker):
    api = ServiceApi(Settings())
    response = apb.ApiErrorResponse(message="unavailable", http_status=503)
    error = WandbApiFailedError(response.message, response)
    send = AsyncMock(side_effect=error)
    mocker.patch.object(
        api,
        "_get_api_session",
        return_value=SimpleNamespace(
            api_id="test-session",
            connection=SimpleNamespace(api_request_and_wait_async=send),
        ),
    )

    with pytest.raises(WandbApiFailedError) as raised:
        await api.execute_graphql_async("query Viewer { viewer { id } }")

    assert raised.value is error
