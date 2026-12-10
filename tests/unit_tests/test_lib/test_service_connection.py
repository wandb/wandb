import asyncio
import threading
from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest
from wandb.proto.wandb_api_pb2 import ApiRequest
from wandb.sdk.lib.asyncio_manager import AsyncioManager
from wandb.sdk.lib.service.service_connection import (
    ServiceConnection,
    WandbApiFailedError,
)


@pytest.fixture
def connection():
    asyncer = AsyncioManager()
    asyncer.start()
    result = object.__new__(ServiceConnection)
    result._asyncer = asyncer
    try:
        yield result
    finally:
        asyncer.join()


@pytest.mark.parametrize("asynchronous", [False, True])
async def test_api_timeout_preserves_explicit_cause(connection, asynchronous):
    timeout = TimeoutError("service wait timed out")
    handle = SimpleNamespace(wait_async=AsyncMock(side_effect=timeout))
    connection.api_request_async = AsyncMock(return_value=handle)

    with pytest.raises(WandbApiFailedError) as raised:
        if asynchronous:
            await connection.api_request_and_wait_async(ApiRequest(), timeout=1)
        else:
            connection.api_request(ApiRequest(), timeout=1)

    assert raised.value.__cause__ is timeout


async def test_api_request_cancellation_reaches_service_wait(connection):
    started = threading.Event()
    cancelled = threading.Event()

    async def wait_async(*, timeout):
        started.set()
        try:
            await asyncio.Event().wait()
        finally:
            cancelled.set()

    connection.api_request_async = AsyncMock(
        return_value=SimpleNamespace(wait_async=wait_async)
    )
    task = asyncio.create_task(connection.api_request_and_wait_async(ApiRequest()))
    while not started.is_set():
        await asyncio.sleep(0)
    task.cancel()
    with pytest.raises(asyncio.CancelledError):
        await task
    # Joining waits for the SDK thread's cancellation cleanup, without an
    # outstanding response wait that would keep the process alive.
    connection._asyncer.join()
    assert cancelled.is_set()
