import asyncio
import json
import os
import signal
import socket
import subprocess
import sys
import textwrap
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from unittest.mock import AsyncMock, MagicMock

import pytest
from wandb.analytics import TelemetryRecorder
from wandb.apis.normalize import normalize_exceptions
from wandb.apis.public.service_api import ServiceApi
from wandb.errors import AuthenticationError, CommError
from wandb.proto.wandb_api_pb2 import ApiErrorResponse
from wandb.sdk.launch.agent.agent import (
    AGENT_POLLING_INTERVAL,
    AGENT_STATUS_MAX_RETRY_INTERVAL,
    LaunchAgent,
)
from wandb.sdk.launch.api import LaunchApi
from wandb.sdk.lib.service.service_connection import WandbApiFailedError
from wandb.sdk.mailbox import HandleAbandonedError
from wandb.sdk.wandb_settings import Settings


def _service_error(cause):
    wait = MagicMock(side_effect=cause)

    @normalize_exceptions
    def request():
        try:
            wait()
        except (TimeoutError, HandleAbandonedError) as cause:
            raise WandbApiFailedError("service request failed") from cause

    with pytest.raises((CommError, WandbApiFailedError)) as error:
        request()
    return error.value


def _service_timeout():
    return _service_error(TimeoutError("service wait timed out"))


def _http_error(status):
    return CommError(
        "status request failed",
        WandbApiFailedError(
            "status request failed",
            ApiErrorResponse(message="status request failed", http_status=status),
        ),
    )


@pytest.fixture(params=[False, True], autouse=True)
def debug_mode(request, monkeypatch):
    monkeypatch.setenv("WANDB_DEBUG", str(request.param).lower())
    return request.param


@pytest.fixture
def agent(mocker):
    mocker.patch.object(LaunchAgent, "_instance", None)
    mocker.patch.object(LaunchAgent, "_init_agent_run")
    api = MagicMock()
    api.settings = {"base_url": "https://invalid"}
    api.create_launch_agent.return_value = {"launchAgentId": "test-agent"}
    api.entity_is_team.return_value = False
    api.get_launch_agent.return_value = {"name": "test-agent", "stopPolling": False}
    api.get_launch_agent_async = AsyncMock(
        side_effect=lambda agent_id: api.get_launch_agent(agent_id)
    )
    api.update_launch_agent_status.return_value = {"success": True}
    result = LaunchAgent(api, {"entity": "test-entity"}, TelemetryRecorder())
    result._wandb_run = MagicMock()
    result._internal_logger = MagicMock()
    result.print_status = MagicMock()
    api.get_launch_agent.reset_mock()
    return result


async def test_loop_recovers_before_dispatching_job_once(mocker, agent):
    agent._api.get_launch_agent.side_effect = [
        _service_timeout(),
        {"stopPolling": False},
        {"stopPolling": True},
    ]
    agent._max_jobs = 2
    existing_job = MagicMock(is_scheduler=False)
    agent._jobs["existing-job"] = existing_job
    agent.get_job_and_queue = AsyncMock(
        return_value=MagicMock(
            job={"runQueueItemId": "new-job", "runSpec": {}}, queue="q"
        )
    )
    agent.run_job = AsyncMock()
    mocker.patch("wandb.sdk.launch.agent.agent.RunQueueItemFileSaver")
    sleep_calls = []

    async def sleep(delay):
        if not sleep_calls:
            assert agent._jobs_event.is_set()
            assert agent._jobs["existing-job"] is existing_job
            agent.get_job_and_queue.assert_not_awaited()
            agent.run_job.assert_not_awaited()
        sleep_calls.append(delay)

    mocker.patch("wandb.sdk.launch.agent.agent.asyncio.sleep", side_effect=sleep)

    await agent.loop()

    assert agent._api.get_launch_agent.call_count == 3
    agent.get_job_and_queue.assert_awaited_once()
    agent.run_job.assert_awaited_once()
    assert sleep_calls[0] == AGENT_POLLING_INTERVAL
    agent._api.update_launch_agent_status.assert_called_once_with(agent._id, "KILLED")
    assert not agent._jobs_event.is_set()


async def test_status_backoff_is_capped_and_resets_after_recovery(mocker, agent):
    agent._api.get_launch_agent.side_effect = [
        *[_service_timeout() for _ in range(10)],
        {"stopPolling": False},
        _service_timeout(),
        {"stopPolling": True},
    ]
    mocker.patch("wandb.sdk.lib.retry._random.random", return_value=0.5)
    sleep = mocker.patch(
        "wandb.sdk.launch.agent.agent.asyncio.sleep", new_callable=AsyncMock
    )

    assert await agent._get_agent_status() == {"stopPolling": False}
    assert await agent._get_agent_status() == {"stopPolling": True}

    delays = [call.args[0] for call in sleep.await_args_list]
    assert delays[0] == AGENT_POLLING_INTERVAL
    assert delays[-2] == AGENT_STATUS_MAX_RETRY_INTERVAL
    assert all(0 < delay <= AGENT_STATUS_MAX_RETRY_INTERVAL for delay in delays)
    assert delays[:10] == sorted(delays[:10])
    assert delays[-1] == AGENT_POLLING_INTERVAL


@pytest.mark.parametrize(
    "error",
    [
        CommError("timeout", TimeoutError()),
        *[_http_error(status) for status in (408, 429, 500, 502, 503, 504)],
        *[_http_error(status).exc for status in (408, 429, 500, 502, 503, 504)],
    ],
)
async def test_status_read_retries_known_transient_errors(mocker, agent, error):
    agent._api.get_launch_agent.side_effect = [error, {"stopPolling": False}]
    sleep = mocker.patch(
        "wandb.sdk.launch.agent.agent.asyncio.sleep", new_callable=AsyncMock
    )

    assert await agent._get_agent_status() == {"stopPolling": False}

    assert agent._api.get_launch_agent.call_count == 2
    sleep.assert_awaited_once()


@pytest.mark.parametrize(
    "error",
    [
        AuthenticationError("authentication failed", TimeoutError()),
        *[_http_error(status) for status in (0, 400, 401, 403, 404, 501)],
        *[_http_error(status).exc for status in (0, 400, 401, 403, 404, 501)],
        CommError("unknown failure"),
        CommError("bad response", ValueError()),
        CommError("service socket reset", ConnectionResetError()),
        CommError("service socket closed", BrokenPipeError()),
        CommError("service stopped", HandleAbandonedError()),
        CommError("service stopped", WandbApiFailedError("service is not running")),
        ValueError("bad response"),
    ],
)
async def test_loop_preserves_permanent_and_unknown_errors(mocker, agent, error):
    agent._api.get_launch_agent.side_effect = error
    agent.get_job_and_queue = AsyncMock()
    sleep = mocker.patch(
        "wandb.sdk.launch.agent.agent.asyncio.sleep", new_callable=AsyncMock
    )

    with pytest.raises(type(error)) as raised:
        await agent.loop()

    assert raised.value is error
    agent.get_job_and_queue.assert_not_awaited()
    sleep.assert_not_awaited()
    assert not agent._jobs_event.is_set()


async def test_closed_service_failure_propagates(agent):
    error = _service_error(HandleAbandonedError())
    agent._api.get_launch_agent.side_effect = error

    with pytest.raises(type(error)) as raised:
        await agent.loop()

    assert raised.value is error
    assert agent._api.get_launch_agent.call_count == 1


@pytest.mark.parametrize("operation", ["read", "write"])
async def test_decorated_launch_api_timeout_recovers(
    mocker, agent, test_api, operation, debug_mode
):
    raw_error = WandbApiFailedError("service wait timed out")
    raw_error.__context__ = TimeoutError()
    mocker.patch.object(test_api._service_api, "execute_graphql", side_effect=raw_error)

    with pytest.raises((CommError, WandbApiFailedError)) as raised:
        if operation == "read":
            test_api.get_launch_agent(agent._id)
        else:
            test_api.update_launch_agent_status(agent._id, "RUNNING")

    expected_type = WandbApiFailedError if debug_mode else CommError
    assert type(raised.value) is expected_type
    if operation == "read":
        agent._api.get_launch_agent.side_effect = [
            raised.value,
            {"stopPolling": False},
        ]
        mocker.patch(
            "wandb.sdk.launch.agent.agent.asyncio.sleep", new_callable=AsyncMock
        )
        assert await agent._get_agent_status() == {"stopPolling": False}
    else:
        agent._api.update_launch_agent_status.side_effect = raised.value
        await agent.update_status("RUNNING")


async def test_status_read_leaves_event_loop_available(agent):
    started = asyncio.Event()
    release = asyncio.Event()

    async def get_status(agent_id):
        started.set()
        await release.wait()
        return {"stopPolling": False}

    agent._api.get_launch_agent_async.side_effect = get_status

    async def monitor_job():
        await started.wait()
        release.set()

    status, _ = await asyncio.gather(agent._get_agent_status(), monitor_job())

    assert status == {"stopPolling": False}


async def test_status_retry_can_be_cancelled(mocker, agent):
    agent._api.get_launch_agent.side_effect = _service_timeout()
    mocker.patch(
        "wandb.sdk.launch.agent.agent.asyncio.sleep", side_effect=asyncio.CancelledError
    )

    with pytest.raises(asyncio.CancelledError):
        await agent.loop()

    assert agent._api.get_launch_agent.call_count == 1
    agent._api.update_launch_agent_status.assert_called_once_with(agent._id, "KILLED")
    assert not agent._jobs_event.is_set()


async def test_loop_survives_heartbeat_timeout(mocker, agent):
    agent._api.get_launch_agent.side_effect = [
        {"stopPolling": False},
        {"stopPolling": False},
        {"stopPolling": True},
    ]
    agent.get_job_and_queue = AsyncMock(return_value=None)
    agent._api.update_launch_agent_status.side_effect = [
        _service_timeout(),
        {"success": True},
    ]
    mocker.patch("wandb.sdk.launch.agent.agent.asyncio.sleep", new_callable=AsyncMock)

    await agent.loop()

    assert agent._api.get_launch_agent.call_count == 3
    assert [
        call.args[1] for call in agent._api.update_launch_agent_status.call_args_list
    ] == [
        "POLLING",
        "KILLED",
    ]


@pytest.mark.parametrize("status", ["POLLING", "RUNNING", "KILLED"])
async def test_status_write_timeout_is_best_effort(agent, status):
    agent._api.update_launch_agent_status.side_effect = _service_timeout()

    await agent.update_status(status)

    assert agent._jobs_event.is_set()
    agent._internal_logger.warn.assert_called_once()


async def test_stop_response_shuts_down_when_status_write_times_out(agent):
    agent._api.get_launch_agent.return_value = {"stopPolling": True}
    agent._api.update_launch_agent_status.side_effect = _service_timeout()
    agent.get_job_and_queue = AsyncMock()

    await agent.loop()

    agent.get_job_and_queue.assert_not_awaited()
    assert not agent._jobs_event.is_set()


async def test_status_write_preserves_permanent_error(agent):
    error = _http_error(403)
    agent._api.update_launch_agent_status.side_effect = error

    with pytest.raises(CommError) as raised:
        await agent.update_status("RUNNING")

    assert raised.value is error


@pytest.mark.wandb_core_only
@pytest.mark.parametrize("operation", ["read", "write"])
@pytest.mark.parametrize(
    "failure, expected_status, expected_requests",
    [("http503", None, None), ("transport", 0, 2), ("oauth401", 401, 1)],
)
async def test_status_failures_through_core_http_transport(
    mocker,
    agent,
    dummy_api_key,
    tmp_path,
    operation,
    failure,
    expected_status,
    expected_requests,
):
    requests = []
    token_requests = []
    token_responses = [
        (200, {"access_token": "short-lived", "expires_in": 60}),
        (401, {"error": "invalid_grant"}),
    ]

    class Handler(BaseHTTPRequestHandler):
        def do_POST(self):
            body = self.rfile.read(int(self.headers["Content-Length"]))
            if self.path == "/oidc/token":
                token_requests.append(body)
                self.respond(*token_responses[min(len(token_requests) - 1, 1)])
                return
            request = json.loads(body)
            requests.append(request)
            if failure == "transport":
                self.connection.shutdown(socket.SHUT_RDWR)
                self.connection.close()
                return
            if len(requests) <= 2:
                status = 503
                result = {"errors": [{"message": "temporarily unavailable"}]}
            else:
                status = 200
                result = {"data": {"launchAgent": {"stopPolling": False}}}
            self.respond(status, result)

        def respond(self, status, result):
            body = json.dumps(result).encode()
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *args):
            pass

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    settings = Settings(
        api_key=dummy_api_key,
        base_url=f"http://127.0.0.1:{server.server_port}",
        x_graphql_retry_max=1,
        x_graphql_retry_wait_min_seconds=0.001,
        x_graphql_retry_wait_max_seconds=0.001,
    )
    if failure == "oauth401":
        token_file = tmp_path / "identity-token"
        token_file.write_text("test-identity-token")
        settings.identity_token_file = str(token_file)
        settings.credentials_file = str(tmp_path / "credentials.json")
    api = object.__new__(LaunchApi)
    api._service_api = ServiceApi(settings, timeout=19)
    agent._api = api
    mocker.patch("wandb.sdk.launch.agent.agent.AGENT_POLLING_INTERVAL", 0)
    try:
        if expected_status is not None:
            with pytest.raises((CommError, WandbApiFailedError)) as raised:
                if operation == "read":
                    await agent._get_agent_status()
                else:
                    await agent.update_status("RUNNING")
            error = raised.value
            raw = error.exc if isinstance(error, CommError) else error
            assert raw.response.http_status == expected_status
            assert len(requests) == expected_requests
            agent._internal_logger.warn.assert_not_called()
        elif operation == "read":
            assert await agent._get_agent_status() == {"stopPolling": False}
            assert len(requests) == 3
            agent._internal_logger.warn.assert_called_once()
        else:
            await agent.update_status("RUNNING")
            assert len(requests) == 2
            agent._internal_logger.warn.assert_called_once()
        if failure == "oauth401":
            assert len(token_requests) == 2
    finally:
        server.shutdown()
        thread.join()
        server.server_close()


@pytest.mark.wandb_core_only
@pytest.mark.skipif(sys.platform == "win32", reason="requires POSIX SIGINT")
def test_sigint_during_status_read_writes_killed_and_exits_promptly(dummy_api_key):
    started = threading.Event()
    release = threading.Event()
    statuses = []

    class Handler(BaseHTTPRequestHandler):
        def do_POST(self):
            request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            if "query LaunchAgent(" in request["query"]:
                started.set()
                release.wait(10)
                result = {"data": {"launchAgent": {"stopPolling": False}}}
            else:
                statuses.append(request["variables"]["agentStatus"])
                result = {"data": {"updateLaunchAgent": {"success": True}}}
            body = json.dumps(result).encode()
            try:
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)
            except (BrokenPipeError, ConnectionResetError):
                pass

        def log_message(self, *args):
            pass

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    code = textwrap.dedent("""\
        import asyncio
        import sys
        import threading
        import wandb
        from wandb.apis.public.service_api import ServiceApi
        from wandb.sdk.launch.api import LaunchApi
        from wandb.sdk.launch.agent.agent import LaunchAgent

        api = object.__new__(LaunchApi)
        api._service_api = ServiceApi(wandb.Settings(
            base_url=sys.argv[1], api_key=sys.argv[2], x_graphql_retry_max=1,
        ), timeout=19)
        agent = object.__new__(LaunchAgent)
        agent._api = api
        agent._id = "test-agent"
        agent._verbosity = 0
        agent._ticks = 0
        agent._jobs_event = threading.Event()
        agent._jobs_event.set()
        agent.print_status = lambda: None
        try:
            asyncio.run(agent.loop())
        except KeyboardInterrupt:
            pass
        finally:
            wandb.teardown()
        print("STOPPED", agent._jobs_event.is_set(), flush=True)
    """)
    process = subprocess.Popen(
        [
            sys.executable,
            "-c",
            code,
            f"http://127.0.0.1:{server.server_port}",
            dummy_api_key,
        ],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        env={**os.environ, "PYTHONPATH": os.pathsep.join(sys.path)},
    )
    try:
        assert started.wait(15), "No HTTP status read reached the server"
        time.sleep(0.1)
        start = time.monotonic()
        os.kill(process.pid, signal.SIGINT)
        stdout, stderr = process.communicate(timeout=3)
        elapsed = time.monotonic() - start
        assert process.returncode == 0, stderr
        assert statuses == ["KILLED"]
        assert "STOPPED False" in stdout
        assert elapsed < 3
    finally:
        if process.poll() is None:
            process.kill()
            process.communicate()
        release.set()
        server.shutdown()
        thread.join()
        server.server_close()
