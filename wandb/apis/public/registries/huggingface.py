"""W&B Public API for Hugging Face registry imports.

The server performs the import; the client only starts it and polls its state.
"""

from __future__ import annotations

import contextlib
import json
import math
import time
from dataclasses import dataclass
from functools import partial
from typing import TYPE_CHECKING, Any, ClassVar, Literal

from typing_extensions import Self, override

from wandb.apis.normalize import normalize_exceptions
from wandb.apis.paginator import RelayPaginator
from wandb.errors import CommError, Error
from wandb.errors.term import termlog
from wandb.sdk.artifacts.exceptions import WaitTimeoutError
from wandb.sdk.lib.service.service_connection import WandbApiFailedError

if TYPE_CHECKING:
    from wandb._pydantic import Connection
    from wandb.apis.public.service_api import ServiceApi
    from wandb.sdk.artifacts._generated import RegistryHuggingFaceImportFragment
    from wandb.sdk.artifacts._generated.registry_hugging_face_import import (
        RegistryHuggingFaceImportRegistryHuggingFaceImport,
    )
    from wandb.sdk.artifacts.artifact import Artifact

HuggingFaceSourceStatus = Literal[
    "OK",
    "EMPTY",
    "GATED",
    "GATED_TERMS_NOT_ACCEPTED",
    "NOT_FOUND",
    "REVISION_NOT_FOUND",
    "TOKEN_INVALID",
    "TOO_LARGE",
    "UNKNOWN",
]
"""The possible statuses of a Hugging Face source check."""

HuggingFaceImportState = Literal[
    "CREATED",
    "STARTING",
    "RUNNING",
    "STOPPING",
    "SUCCEEDED",
    "FAILED",
    "STOPPED",
]
"""The possible states of a Hugging Face import."""

_TERMINAL_STATES = frozenset({"SUCCEEDED", "FAILED", "STOPPED"})
"""Import states after which no more progress is expected."""


@dataclass(frozen=True)
class HuggingFaceSourceFile:
    """A single file in a Hugging Face repository."""

    path: str
    """The path of the file in the repository."""

    size_bytes: int | None
    """The size of the file in bytes, if known."""


@dataclass(frozen=True)
class HuggingFaceSource:
    """The result of checking a Hugging Face repository as an import source.

    Returned by `Api.check_huggingface_source()`.
    """

    repo_id: str
    """The Hugging Face repo id that was checked, e.g. `org/name`."""

    revision: str | None
    """The requested revision (branch, tag or commit), if any."""

    status: HuggingFaceSourceStatus
    """The outcome of the check. `UNKNOWN` is inconclusive, not a rejection."""

    message: str | None
    """A human-readable detail about the status, if the server returned one."""

    resolved_revision: str | None
    """The commit the requested revision resolved to, if it resolved."""

    size_bytes: int | None
    """Total repository size at the resolved revision.

    `None` unless the Hub reported every file's size.
    """

    files: tuple[HuggingFaceSourceFile, ...]
    """The files that would be imported."""


@dataclass(frozen=True)
class HuggingFaceImportEvent:
    """An event in the history of a Hugging Face import."""

    id: str
    """The unique ID of the event."""

    time: str
    """When the event occurred."""

    name: str
    """The name of the event."""

    message: str | None
    """A human-readable detail, if the server recorded one."""


class HuggingFaceImportCreationError(CommError):
    """The SDK could not confirm creation of a Hugging Face import.

    If the outcome is uncertain, retry the same request with
    `idempotency_key=error.idempotency_key` to avoid a duplicate import.
    """

    def __init__(
        self, message: str, *, idempotency_key: str, exc: Exception | None = None
    ) -> None:
        self.idempotency_key = idempotency_key
        """The key sent with the original create request."""
        self._original_message = message
        super().__init__(f"{message} (idempotency_key={idempotency_key!r})", exc)

    def __reduce__(self) -> tuple[partial[Self], tuple[str]]:
        # The underlying transport exception may not be pickleable.
        return partial(type(self), idempotency_key=self.idempotency_key), (
            self._original_message,
        )


class HuggingFaceImportError(Error):
    """A Hugging Face import finished unsuccessfully.

    Raised by `HuggingFaceImport.wait()` when the import fails or is stopped.
    """

    def __init__(
        self,
        import_id: str,
        state: str,
        error_code: str | None,
        error_message: str | None,
    ) -> None:
        self.import_id = import_id
        """The ID of the import that did not succeed."""

        self.state = state
        """The terminal state of the import (`FAILED` or `STOPPED`)."""

        self.error_code = error_code
        """The error code recorded by the server, if any."""

        self.error_message = error_message
        """The error message recorded by the server, if any."""

        detail = error_message or error_code or "no error details"
        super().__init__(f"Hugging Face import {import_id!r} {state.lower()}: {detail}")

    def __reduce__(self) -> tuple[type[Self], tuple[str, str, str | None, str | None]]:
        return type(self), (
            self.import_id,
            self.state,
            self.error_code,
            self.error_message,
        )


class HuggingFaceImport:
    """A handle to a server-side Hugging Face import.

    Returned by `Registry.import_from_huggingface()` and
    `Api.huggingface_import()`. The import runs on the server; this object
    only reports and polls its state.
    """

    def __init__(
        self,
        service_api: ServiceApi,
        attrs: RegistryHuggingFaceImportFragment,
    ):
        self._service_api = service_api
        self._current = attrs

    @property
    def id(self) -> str:
        """The unique ID of the import."""
        return self._current.id

    @property
    def state(self) -> HuggingFaceImportState:
        """The current state of the import."""
        return self._current.state.value  # type: ignore[return-value]

    @property
    def phase(self) -> str | None:
        """The worker phase while the import is running."""
        return self._current.phase

    @property
    def error_code(self) -> str | None:
        """The error code, fetched on first access for a failed list or create result."""
        details = self._failure_details()
        return details.error_code if details else None

    @property
    def error_message(self) -> str | None:
        """The error message, fetched with `error_code` for failed imports."""
        details = self._failure_details()
        return details.error_message if details else None

    def _failure_details(
        self,
    ) -> RegistryHuggingFaceImportRegistryHuggingFaceImport | None:
        if self.state in ("FAILED", "STOPPED") and self._attrs_with_events() is None:
            self.refresh()
        return self._attrs_with_events()

    @property
    def stats(self) -> dict[str, Any] | None:
        """Import statistics reported by the worker, if any."""
        if (stats := self._current.stats) is None:
            return None
        return json.loads(stats)

    @property
    def created_at(self) -> str:
        """When the import was created."""
        return self._current.created_at

    @property
    def terminal_at(self) -> str | None:
        """When the import reached a terminal state, if it has."""
        return self._current.terminal_at

    @property
    def repo_id(self) -> str:
        """The Hugging Face repo id being imported, e.g. `org/name`."""
        return self._current.hf_repo_id

    @property
    def requested_revision(self) -> str:
        """The revision the import was requested with."""
        return self._current.hf_requested_revision

    @property
    def resolved_revision(self) -> str | None:
        """The commit the requested revision resolved to, if resolved."""
        return self._current.hf_resolved_revision

    @property
    def entity(self) -> str | None:
        """The entity whose project receives the imported artifact."""
        if entity := self._current.entity:
            return entity.name
        return None

    @property
    def project(self) -> str | None:
        """The project that receives the imported artifact."""
        if project := self._current.project:
            return project.name
        return None

    @property
    def registry(self) -> str | None:
        """The name of the destination registry, without the `wandb-registry-`
        prefix."""
        from wandb.sdk.artifacts._validators import remove_registry_prefix

        if project := self._current.registry_project:
            return remove_registry_prefix(project.name)
        return None

    @property
    def collection(self) -> str | None:
        """The name of the destination registry collection."""
        return self._current.registry_collection_name

    @property
    def artifact_ref(self) -> str | None:
        """The `entity/project/name:alias` ref of the imported artifact.

        `None` until the import produces one."""
        return self._current.artifact_ref

    @property
    def registry_ref(self) -> str | None:
        """The `entity/project/name:alias` ref of the linked registry version.

        `None` until the import produces one."""
        return self._current.registry_ref

    @property
    def events(self) -> list[HuggingFaceImportEvent]:
        """The events recorded for the import, oldest first.

        List and create responses omit events. They are loaded by `refresh()`,
        `wait()`, or fetching failure details.
        """
        if (current := self._attrs_with_events()) is None:
            return []
        return [
            HuggingFaceImportEvent(
                id=edge.node.id,
                time=edge.node.time,
                name=edge.node.name,
                message=edge.node.message,
            )
            for edge in current.events.edges
        ]

    def _attrs_with_events(
        self,
    ) -> RegistryHuggingFaceImportRegistryHuggingFaceImport | None:
        """The loaded attrs if they include the import's events, else `None`."""
        from wandb.sdk.artifacts._generated.registry_hugging_face_import import (
            RegistryHuggingFaceImportRegistryHuggingFaceImport,
        )

        if isinstance(
            self._current, RegistryHuggingFaceImportRegistryHuggingFaceImport
        ):
            return self._current
        return None

    @property
    def done(self) -> bool:
        """Whether the import reached a terminal state."""
        return self.state in _TERMINAL_STATES

    @normalize_exceptions
    def refresh(self, *, timeout: float | None = None) -> Self:
        """Re-fetch the import's state from the server.

        Args:
            timeout: Maximum request time in seconds. Defaults to the API timeout.

        Returns:
            This `HuggingFaceImport`, updated in place.

        Raises:
            CommError: If the import no longer exists or the request fails.
        """
        self._current = (
            type(self)._from_id(self._service_api, self.id, timeout=timeout)._current
        )
        return self

    @classmethod
    def _from_id(
        cls, service_api: ServiceApi, id: str, *, timeout: float | None = None
    ) -> Self:
        from wandb.sdk.artifacts._generated import REGISTRY_HUGGING_FACE_IMPORT_GQL
        from wandb.sdk.artifacts._generated import (
            RegistryHuggingFaceImport as _RegistryHuggingFaceImport,
        )

        result = service_api.execute_graphql(
            REGISTRY_HUGGING_FACE_IMPORT_GQL,
            variables={"id": id},
            timeout=timeout,
            parse=_RegistryHuggingFaceImport.model_validate_json,
        )
        if (fragment := result.registry_hugging_face_import) is None:
            raise ValueError(f"Hugging Face import {id!r} was not found.")
        return cls(service_api, fragment)

    def wait(self, timeout: float | None = None, *, poll_interval: float = 5.0) -> Self:
        """Poll the server until the import reaches a terminal state.

        A finished handle from `Api.huggingface_imports()` or
        `Registry.import_from_huggingface()` tries to load events and error
        details once within the remaining time.

        Args:
            timeout: Maximum number of seconds to wait. `None` waits
                indefinitely.
            poll_interval: Seconds between state polls. If the timeout is
                positive and at most one interval, the first poll starts
                immediately. No poll starts once the timeout expires. A poll
                already in flight can still return a terminal result.

        Returns:
            This `HuggingFaceImport` once it has `SUCCEEDED`.

        Raises:
            ValueError: If `poll_interval` is not positive or either timing
                argument is non-finite.
            WaitTimeoutError: If `timeout` elapsed first.
            HuggingFaceImportError: If the import `FAILED` or was `STOPPED`.
            CommError: If the server cannot be reached. The import may
                still be running; resume waiting with the command logged.
        """
        self._validate_wait_args(timeout, poll_interval)
        deadline = None if timeout is None else time.monotonic() + timeout
        delay = (
            0.0 if timeout is not None and timeout <= poll_interval else poll_interval
        )
        logged_phase: str | None = None
        seen_event_ids: set[str] = set()
        try:
            self._load_finished_events(deadline)
            while True:
                if self.phase is not None and self.phase != logged_phase:
                    termlog(f"Hugging Face import {self.id}: {self.phase}")
                logged_phase = self.phase
                self._log_new_events(seen_event_ids)

                if self.done:
                    break

                self._poll(deadline, timeout, delay)
                delay = poll_interval
        except KeyboardInterrupt:
            termlog(
                f"Hugging Face import {self.id} is still running on the server."
                f" Resume waiting with {self._resume_command()}."
            )
            raise
        except CommError:
            termlog(
                f"Lost contact with Hugging Face import {self.id};"
                " it may still be running on the server."
                f" Resume waiting with {self._resume_command()}."
            )
            raise

        if self.state in ("FAILED", "STOPPED"):
            # Don't trigger another request if the best-effort refresh failed.
            details = self._attrs_with_events()
            raise HuggingFaceImportError(
                import_id=self.id,
                state=self.state,
                error_code=details.error_code if details else None,
                error_message=details.error_message if details else None,
            )
        return self

    @staticmethod
    def _validate_wait_args(timeout: float | None, poll_interval: float) -> None:
        if not math.isfinite(poll_interval) or poll_interval <= 0:
            raise ValueError("poll_interval must be positive and finite")
        if timeout is not None and not math.isfinite(timeout):
            raise ValueError("timeout must be finite or None")

    def _resume_command(self) -> str:
        return (
            f"api.huggingface_import({self.id!r}).wait()"
            " using the same API client or one configured identically"
        )

    def _log_new_events(self, seen_event_ids: set[str]) -> None:
        for event in self.events:
            if event.id not in seen_event_ids:
                seen_event_ids.add(event.id)
                detail = f": {event.message}" if event.message else ""
                termlog(f"Hugging Face import {self.id}: {event.name}{detail}")

    def _load_finished_events(self, deadline: float | None) -> None:
        # Best effort: the terminal state is already known, so a failed or
        # out-of-budget event fetch must not change the outcome of wait().
        if self.done and self._attrs_with_events() is None:
            # Debug mode can propagate raw errors, including service disconnects.
            with contextlib.suppress(Exception):
                self._refresh_before(deadline)

    def _refresh_before(self, deadline: float | None) -> bool:
        """Whether a refresh completed within the wait budget."""
        if deadline is None:
            self.refresh()
            return True
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            return False
        if (limit := self._service_api._timeout) is not None:
            remaining = min(remaining, limit)
        try:
            self.refresh(timeout=remaining)
        except (CommError, WandbApiFailedError):
            # Debug mode preserves the raw service exception.
            if time.monotonic() < deadline:
                raise
            return False
        return time.monotonic() <= deadline

    def _poll(
        self, deadline: float | None, timeout: float | None, delay: float
    ) -> None:
        if deadline is not None:
            delay = min(delay, deadline - time.monotonic())
        if delay > 0:
            time.sleep(delay)
        if not self._refresh_before(deadline) and not self.done:
            raise WaitTimeoutError(
                f"Hugging Face import {self.id!r} did not finish within"
                f" {timeout} seconds (state: {self.state})."
            )

    @normalize_exceptions
    def artifact(self) -> Artifact | None:
        """The imported artifact, or `None` until the import produces one."""
        from wandb.sdk.artifacts.artifact import Artifact

        if (artifact := self._current.artifact) is None:
            return None
        # The global ID cache may hold a registry link or another client's artifact.
        return Artifact._fetch_by_id(artifact.id, self._service_api)

    @normalize_exceptions
    def registry_artifact(self) -> Artifact | None:
        """Fetch the current registry link, or `None` if it is unavailable.

        A collection can be renamed and its old name reused. Resolve the
        membership through the import ID, never through the snapshot path.
        """
        from wandb.sdk.artifacts._generated import (
            REGISTRY_HUGGING_FACE_IMPORT_MEMBERSHIP_GQL,
            RegistryHuggingFaceImportMembership,
        )
        from wandb.sdk.artifacts._gqlutils import membership_gql_options

        from ._utils import artifact_from_membership

        omit_fields, omit_variables = membership_gql_options(self._service_api)
        result = self._service_api.execute_graphql(
            REGISTRY_HUGGING_FACE_IMPORT_MEMBERSHIP_GQL,
            variables={"id": self.id},
            parse=RegistryHuggingFaceImportMembership.model_validate_json,
            omit_fields=omit_fields,
            omit_variables=omit_variables,
        )
        if not (
            (current := result.registry_hugging_face_import)
            and (membership := current.registry_membership)
        ):
            return None
        return artifact_from_membership(membership, self._service_api)

    def __repr__(self) -> str:
        return f"<HuggingFaceImport {self.id} ({self.repo_id}, {self.state})>"


class HuggingFaceImports(
    RelayPaginator["RegistryHuggingFaceImportFragment", HuggingFaceImport]
):
    """A lazy iterator of `HuggingFaceImport` objects.

    Returned by `Api.huggingface_imports()`.
    """

    QUERY: ClassVar[str | None] = None
    last_response: Connection[RegistryHuggingFaceImportFragment] | None

    def __init__(
        self,
        service_api: ServiceApi,
        variables: dict[str, Any],
        per_page: int = 50,
        start: str | None = None,
    ):
        if self.QUERY is None:
            from wandb.sdk.artifacts._generated import REGISTRY_HUGGING_FACE_IMPORTS_GQL

            type(self).QUERY = REGISTRY_HUGGING_FACE_IMPORTS_GQL

        super().__init__(
            service_api, variables=variables, per_page=per_page, start=start
        )

    @override
    @normalize_exceptions
    def _update_response(self) -> None:
        """Fetch and parse the response data for the current page."""
        from wandb._pydantic import Connection
        from wandb.sdk.artifacts._generated import RegistryHuggingFaceImports

        result = self._execute_query(
            parse=RegistryHuggingFaceImports.model_validate_json
        )
        if (org := result.organization) is None:
            raise CommError(
                f"Organization {self.variables['organization']!r} was not found."
            )
        self.last_response = Connection.model_validate(
            org.registry_hugging_face_imports
        )

    def _convert(self, node: RegistryHuggingFaceImportFragment) -> HuggingFaceImport:
        return HuggingFaceImport(self._service_api, node)
