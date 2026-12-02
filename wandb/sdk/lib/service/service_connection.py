from __future__ import annotations

import atexit
import os
import pathlib
import signal
import sys
import threading
from collections.abc import Callable

from wandb.proto import (
    wandb_api_pb2,
    wandb_settings_pb2,
    wandb_sweep_scheduler_pb2,
    wandb_sync_pb2,
)
from wandb.proto import wandb_server_pb2 as spb
from wandb.sdk import wandb_settings
from wandb.sdk.interface.interface import InterfaceBase
from wandb.sdk.interface.interface_sock import InterfaceSock
from wandb.sdk.lib import asyncio_manager
from wandb.sdk.lib.exit_hooks import ExitHooks
from wandb.sdk.mailbox import HandleAbandonedError, MailboxClosedError
from wandb.sdk.mailbox.mailbox_handle import MailboxHandle

from . import service_process, service_token
from .service_client import ServiceClient
from .service_finalizer import ServiceFinalizer


class WandbAttachFailedError(Exception):
    """Failed to attach to a run."""


class WandbApiFailedError(Exception):
    """Failed to execute an API request to wandb-core."""

    def __init__(
        self,
        message: str,
        response: wandb_api_pb2.ApiErrorResponse | None = None,
    ):
        super().__init__(message)
        self.response = response


def connect_to_service(
    asyncer: asyncio_manager.AsyncioManager,
    settings: wandb_settings.Settings,
) -> ServiceConnection:
    """Connect to the service process, starting one up if necessary."""
    token = service_token.from_env()

    if token:
        return ServiceConnection(
            asyncer=asyncer,
            client=token.connect(asyncer=asyncer),
            proc=None,
        )
    else:
        return _start_and_connect_service(asyncer, settings)


def _start_and_connect_service(
    asyncer: asyncio_manager.AsyncioManager,
    settings: wandb_settings.Settings,
) -> ServiceConnection:
    """Start a service process and returns a connection to it.

    An atexit hook is registered to tear down the service process and wait for
    it to complete. The hook does not run in processes started using the
    multiprocessing module.
    """
    proc = service_process.start(settings)

    client = proc.token.connect(asyncer=asyncer)
    proc.token.save_to_env()

    hooks = ExitHooks()
    hooks.hook()
    _exit_on_sigterm()

    def teardown_atexit():
        conn.teardown(hooks.exit_code)

    conn = ServiceConnection(
        asyncer=asyncer,
        client=client,
        proc=proc,
        cleanup=lambda: atexit.unregister(teardown_atexit),
    )

    atexit.register(teardown_atexit)

    return conn


def _exit_on_sigterm() -> None:
    """Make an unhandled SIGTERM exit the interpreter instead of killing it.

    The atexit hooks then run, so runs finish uploading. A second SIGTERM
    kills the process. Does nothing if the program already handles SIGTERM
    or if this is not the main thread, and stands down if the program installs
    its own handler later, even one that calls this one.
    """
    if (
        threading.current_thread() is not threading.main_thread()
        or signal.getsignal(signal.SIGTERM) is not signal.SIG_DFL
    ):
        return

    pid = os.getpid()

    def on_sigterm(signum: int, _frame: object) -> None:
        if signal.getsignal(signum) is not on_sigterm:
            return
        signal.signal(signum, signal.SIG_DFL)
        if os.getpid() != pid:
            os.kill(os.getpid(), signum)
        else:
            sys.exit(128 + signum)

    signal.signal(signal.SIGTERM, on_sigterm)


class ServiceConnection:
    """A connection to the W&B internal service process.

    None of the synchronous methods may be called in an asyncio context.
    """

    def __init__(
        self,
        asyncer: asyncio_manager.AsyncioManager,
        client: ServiceClient,
        proc: service_process.ServiceProcess | None,
        cleanup: Callable[[], None] | None = None,
    ):
        """Returns a new ServiceConnection.

        Args:
            asyncer: An asyncio runner.
            client: A client for communicating with the service over a socket.
            proc: The service process if we own it, or None otherwise.
            cleanup: A callback to run on teardown before doing anything.
        """
        self._asyncer = asyncer
        self._client = client
        self._finalizer = ServiceFinalizer(asyncer, client)

        self._proc = proc
        self._torn_down = False
        self._cleanup = cleanup

    @property
    def owns_service(self) -> bool:
        """Whether this connection owns the wandb-core service process.

        If True, teardown() will shut down the service process. If False, the
        service process is externally managed (e.g. via WANDB_SERVICE).
        """
        return self._proc is not None

    async def init_sync(
        self,
        paths: set[pathlib.Path],
        settings: wandb_settings.Settings,
        *,
        cwd: pathlib.Path | None,
        live: bool,
        entity: str,
        project: str,
        run_id: str,
        job_type: str,
        tag_replacements: dict[str, str],
    ) -> MailboxHandle[wandb_sync_pb2.ServerInitSyncResponse]:
        """Send a ServerInitSyncRequest."""
        init_sync = wandb_sync_pb2.ServerInitSyncRequest(
            path=(str(path) for path in paths),
            cwd=str(cwd) if cwd else "",
            live=live,
            settings=settings.to_proto(),
            new_entity=entity,
            new_project=project,
            new_run_id=run_id,
            new_job_type=job_type,
            tag_replacements=tag_replacements,
        )
        request = spb.ServerRequest(init_sync=init_sync)

        handle = await self._client.deliver(request)
        return handle.map(lambda r: r.init_sync_response)

    async def sync(
        self,
        id: str,
        *,
        parallelism: int,
    ) -> MailboxHandle[wandb_sync_pb2.ServerSyncResponse]:
        """Send a ServerSyncRequest."""
        sync = wandb_sync_pb2.ServerSyncRequest(id=id, parallelism=parallelism)
        request = spb.ServerRequest(sync=sync)

        handle = await self._client.deliver(request)
        return handle.map(lambda r: r.sync_response)

    def api_init_request(
        self,
        settings: wandb_settings_pb2.Settings,
    ) -> wandb_api_pb2.ServerApiInitResponse:
        """Tells wandb-core to initialize resources for handling API requests."""
        api_init_request = wandb_api_pb2.ServerApiInitRequest(
            settings=settings,
            service_name="wandb",
        )
        request = spb.ServerRequest(api_init_request=api_init_request)
        handle = self._asyncer.run(lambda: self._client.deliver(request))

        try:
            response = handle.wait_or(timeout=10)
        except (MailboxClosedError, HandleAbandonedError):
            raise WandbApiFailedError(
                "Failed to initialize API resources:"
                + " the service process is not running.",
            ) from None
        except TimeoutError:
            raise WandbApiFailedError(
                "Failed to initialize API resources:"
                + " the service process is busy and did not respond in time.",
            ) from None

        if response.api_init_response.error_message:
            raise WandbApiFailedError(response.api_init_response.error_message)

        return response.api_init_response

    def finalize(
        self,
        obj: object,
        cleanup: spb.ServerRequest,
    ) -> Callable[[], None]:
        """Send a cleanup request when the object is garbage collected.

        The request must not reference the object, or else it will never be
        garbage collected. The request is not guaranteed to be sent before
        the connection is closed, so any resource it would clean up must also be
        cleaned up automatically by wandb-core when this connection closes.

        Returns:
            A callback that can be used to send the cleanup request immediately.
        """
        return self._finalizer.finalize(obj, cleanup)

    async def sync_status(
        self,
        id: str,
    ) -> MailboxHandle[wandb_sync_pb2.ServerSyncStatusResponse]:
        """Send a ServerSyncStatusRequest."""
        sync_status = wandb_sync_pb2.ServerSyncStatusRequest(id=id)
        request = spb.ServerRequest(sync_status=sync_status)

        handle = await self._client.deliver(request)
        return handle.map(lambda r: r.sync_status_response)

    async def init_sweep_scheduler(
        self,
        settings: wandb_settings.Settings,
        *,
        entity: str,
        project: str,
        sweep_id: str,
        batch_size: int,
        poll_interval_seconds: float,
    ) -> MailboxHandle[wandb_sweep_scheduler_pb2.SweepSchedulerServerInitResponse]:
        """Send a SweepSchedulerClientInitRequest."""
        init = wandb_sweep_scheduler_pb2.SweepSchedulerClientInitRequest(
            entity=entity,
            project=project,
            sweep_id=sweep_id,
            settings=settings.to_proto(),
            batch_size=batch_size,
            poll_interval_seconds=poll_interval_seconds,
        )
        request = spb.ServerRequest(sweep_scheduler_init=init)

        handle = await self._client.deliver(request)
        return handle.map(lambda r: r.sweep_scheduler_init_response)

    async def sweep_scheduler_next_task(
        self,
        session_id: str,
        result: wandb_sweep_scheduler_pb2.SweepSchedulerClientTaskResult | None,
    ) -> MailboxHandle[wandb_sweep_scheduler_pb2.SweepSchedulerServerNextTaskResponse]:
        """Send a SweepSchedulerClientNextTaskRequest.

        This is a long poll: the response arrives once the scheduler's next
        task is ready, up to roughly one poll interval later.
        """
        next_task = wandb_sweep_scheduler_pb2.SweepSchedulerClientNextTaskRequest(
            session_id=session_id,
            result=result,
        )
        request = spb.ServerRequest(sweep_scheduler_next_task=next_task)

        handle = await self._client.deliver(request)
        return handle.map(lambda r: r.sweep_scheduler_next_task_response)

    async def stop_sweep_scheduler(self, session_id: str) -> None:
        """Publish a SweepSchedulerClientStopRequest.

        Fire-and-forget: the scheduler answers the outstanding long poll
        with a Done task instead of responding to this request.
        """
        stop = wandb_sweep_scheduler_pb2.SweepSchedulerClientStopRequest(
            session_id=session_id
        )
        await self._client.publish(spb.ServerRequest(sweep_scheduler_stop=stop))

    async def api_request_async(
        self,
        api_request: wandb_api_pb2.ApiRequest,
    ) -> MailboxHandle[wandb_api_pb2.ApiResponse]:
        """Send an ApiRequest and return a handle to the response."""
        request = spb.ServerRequest()
        request.api_request.CopyFrom(api_request)

        handle = await self._client.deliver(request)
        return handle.map(lambda r: r.api_response)

    def api_request(
        self,
        api_request: wandb_api_pb2.ApiRequest,
        timeout: float | None = None,
    ) -> wandb_api_pb2.ApiResponse:
        """Send an ApiRequest and wait for a response."""
        handle = self._asyncer.run(lambda: self.api_request_async(api_request))
        try:
            response = handle.wait_or(timeout=timeout)
        except (MailboxClosedError, HandleAbandonedError):
            raise WandbApiFailedError(
                "Failed to execute API request:"
                + " the service process is not running.",
            ) from None
        except TimeoutError:
            raise WandbApiFailedError(
                "Failed to execute API request:"
                + " the service process is busy and did not respond in time.",
            ) from None

        if response.HasField("api_error_response"):
            raise WandbApiFailedError(
                response.api_error_response.message,
                response.api_error_response,
            )
        return response

    def api_publish(self, api_request: wandb_api_pb2.ApiRequest) -> None:
        """Publish an ApiRequest without waiting for a response."""
        request = spb.ServerRequest()
        request.api_request.CopyFrom(api_request)
        self._asyncer.run(lambda: self._client.publish(request))

    def inform_init(
        self,
        settings: wandb_settings_pb2.Settings,
        run_id: str,  # TODO: remove and use the settings param
    ) -> InterfaceBase:
        """Declare a run in wandb-core.

        Args:
            settings: The settings for the run.
            run_id: The run's ID, which must match settings.run_id.

        Returns:
            An interface for sending messages for the run.

        Raises:
            ServerResponseError: If there was an error, like if the run ID
                is already in use.
        """
        request = spb.ServerInformInitRequest()
        request.settings.CopyFrom(settings)
        request._info.stream_id = run_id

        async def init_and_wait_for_response() -> None:
            server_request = spb.ServerRequest(inform_init=request)
            handle = await self._client.deliver(server_request)
            await handle.wait_async(timeout=None)

        self._asyncer.run(init_and_wait_for_response)

        return InterfaceSock(
            self._asyncer,
            self._client,
            stream_id=run_id,
        )

    def inform_finish(self, run_id: str) -> None:
        """Send an finish request to the service."""
        request = spb.ServerInformFinishRequest()
        request._info.stream_id = run_id
        self._asyncer.run(
            lambda: self._client.publish(spb.ServerRequest(inform_finish=request))
        )

    def inform_attach(
        self,
        attach_id: str,
    ) -> tuple[wandb_settings_pb2.Settings, InterfaceBase]:
        """Attach to a run already running in wandb-core.

        Raises a WandbAttachFailedError if attaching is not possible.

        Returns:
            The run's settings and an interface for sending messages.
        """
        request = spb.ServerRequest()
        request.inform_attach._info.stream_id = attach_id

        try:
            handle = self._asyncer.run(lambda: self._client.deliver(request))
            response = handle.wait_or(timeout=10)

        except (MailboxClosedError, HandleAbandonedError):
            raise WandbAttachFailedError(
                "Failed to attach: the service process is not running.",
            ) from None

        except TimeoutError:
            raise WandbAttachFailedError(
                "Failed to attach because the run does not belong to"
                + " the current service process, or because the service"
                + " process is busy (unlikely)."
            ) from None

        settings = response.inform_attach_response.settings
        interface = InterfaceSock(
            self._asyncer,
            self._client,
            stream_id=attach_id,
        )
        return settings, interface

    def teardown(self, exit_code: int) -> int | None:
        """Close the connection.

        Stop reading responses on the connection, and if this connection owns
        the service process, send a teardown message and wait for it to shut
        down.

        This may only be called once.

        Returns:
            The exit code of the service process, or None if the process was
            not owned by this connection.
        """
        if self._torn_down:
            raise AssertionError("Already torn down.")
        self._torn_down = True

        if self._cleanup:
            self._cleanup()

        if not self._proc:
            return None

        # Clear the service token to prevent new connections to the process.
        service_token.clear_service_in_env()

        async def publish_teardown_and_close() -> None:
            await self._client.publish(
                spb.ServerRequest(
                    inform_teardown=spb.ServerInformTeardownRequest(
                        exit_code=exit_code,
                    )
                ),
            )
            await self._client.close()

        self._finalizer.close()
        self._asyncer.run(publish_teardown_and_close)

        return self._proc.join()
