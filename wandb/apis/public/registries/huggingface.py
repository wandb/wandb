"""W&B Public API for Hugging Face registry imports.

The server performs the import. The client can inspect its state.
"""

from __future__ import annotations

import json
from dataclasses import dataclass
from typing import TYPE_CHECKING, Any, ClassVar, Literal

from typing_extensions import Self, override

from wandb.apis.normalize import normalize_exceptions
from wandb.apis.paginator import RelayPaginator
from wandb.errors import CommError

if TYPE_CHECKING:
    from wandb._pydantic import Connection
    from wandb.apis.public.service_api import ServiceApi
    from wandb.sdk.artifacts._generated import RegistryHuggingFaceImportFragment
    from wandb.sdk.artifacts._generated.registry_hugging_face_import import (
        RegistryHuggingFaceImportRegistryHuggingFaceImport,
    )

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


class HuggingFaceImport:
    """A handle to a server-side Hugging Face import.

    Returned by `Api.huggingface_import()` and `Api.huggingface_imports()`.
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
        """The error code, fetched on first access for a failed list result."""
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

        List responses omit events. Use `refresh()` to load them.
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
