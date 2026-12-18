from __future__ import annotations

import json
from abc import ABC, abstractmethod
from collections.abc import Callable, Iterable, Iterator, Mapping, Sized
from typing import TYPE_CHECKING, Any, ClassVar, Generic, TypeVar, overload

from wandb._strutils import nameof

if TYPE_CHECKING:
    from wandb._pydantic import Connection
    from wandb.apis.public.service_api import ServiceApi

_T = TypeVar("_T")

_WandbT = TypeVar("_WandbT")
"""Generic type variable for a W&B object."""

_NodeT = TypeVar("_NodeT")
"""Generic type variable for a parsed GraphQL relay node."""


class Paginator(Iterator[_WandbT], ABC):
    """An iterator for paginated objects from GraphQL requests."""

    QUERY: str | ClassVar[str | None]

    def __init__(
        self,
        service_api: ServiceApi,
        variables: Mapping[str, Any],
        per_page: int = 50,  # We don't allow unbounded paging
        *,
        omit_variables: Iterable[str] | None = None,
        omit_fragments: Iterable[str] | None = None,
        omit_fields: Iterable[str] | None = None,
        rename_fields: Mapping[str, str] | None = None,
    ):
        self._service_api = service_api

        # shallow copy partly guards against mutating the original input
        self.variables: dict[str, Any] = dict(variables)

        self.per_page: int = per_page
        self.objects: list[_WandbT] = []
        self.index: int = -1
        self.last_response: Any | None = None

        # GraphQL-document rewrites applied server-side on each page fetch.
        # Used to strip parts of the generated query the deployed W&B server
        # version does not support.
        self._omit_variables = list(omit_variables) if omit_variables else None
        self._omit_fragments = list(omit_fragments) if omit_fragments else None
        self._omit_fields = list(omit_fields) if omit_fields else None
        self._rename_fields = dict(rename_fields) if rename_fields else None

    def __iter__(self) -> Iterator[_WandbT]:
        self.index = -1
        return self

    @property
    @abstractmethod
    def more(self) -> bool:
        """Whether there are more pages to be fetched."""
        raise NotImplementedError

    @property
    @abstractmethod
    def cursor(self) -> str | None:
        """The start cursor to use for the next fetched page."""
        raise NotImplementedError

    @abstractmethod
    def convert_objects(self) -> Iterable[_WandbT]:
        """Convert the last fetched response data into the iterated objects."""
        raise NotImplementedError

    def update_variables(self) -> None:
        """Update the query variables for the next page fetch."""
        self.variables.update({"perPage": self.per_page, "cursor": self.cursor})

    def _execute_query(self, parse: Callable[[str], _T] = json.loads) -> _T:
        """Run self.QUERY with the paginator's compat options."""
        return self._service_api.execute_graphql(
            self.QUERY,
            variables=self.variables,
            parse=parse,
            omit_variables=self._omit_variables,
            omit_fragments=self._omit_fragments,
            omit_fields=self._omit_fields,
            rename_fields=self._rename_fields,
        )

    def _update_response(self) -> None:
        """Fetch and store the response data for the next page."""
        self.last_response = self._execute_query()

    def _load_page(self) -> bool:
        """Fetch the next page, if any, returning True and storing the response if there was one."""
        if not self.more:
            return False
        self.update_variables()
        self._update_response()
        self.objects.extend(self.convert_objects())
        return True

    @overload
    def __getitem__(self, index: int) -> _WandbT: ...
    @overload
    def __getitem__(self, index: slice) -> list[_WandbT]: ...

    def __getitem__(self, index: int | slice) -> _WandbT | list[_WandbT]:
        loaded = True
        stop = index.stop if isinstance(index, slice) else index
        while loaded and stop > len(self.objects) - 1:
            loaded = self._load_page()
        return self.objects[index]

    def __next__(self) -> _WandbT:
        self.index += 1
        if len(self.objects) <= self.index:
            if not self._load_page():
                raise StopIteration
            if len(self.objects) <= self.index:
                raise StopIteration
        return self.objects[self.index]

    next = __next__


class SizedPaginator(Paginator[_WandbT], Sized, ABC):
    """A Paginator for objects with a known total count."""

    last_response: dict[str, Any] | None = None

    def __len__(self) -> int:
        if self._length is None:
            self._load_page()
        if self._length is None:
            raise ValueError("Object doesn't provide length")
        return self._length

    @property
    @abstractmethod
    def _length(self) -> int | None:
        raise NotImplementedError


class RelayPaginator(Paginator[_WandbT], Generic[_NodeT, _WandbT], ABC):
    """A Paginator for GQL relay-style nodes parsed via Pydantic."""

    last_response: Connection[_NodeT] | None

    _start: str | None
    """Optional, opaque cursor used to "resume" pagination from a previous query.

    If present, this is only used to fetch the first page.
    """

    def __init__(
        self,
        service_api: ServiceApi,
        variables: Mapping[str, Any],
        per_page: int = 50,
        start: str | None = None,
        *,
        omit_variables: Iterable[str] | None = None,
        omit_fragments: Iterable[str] | None = None,
        omit_fields: Iterable[str] | None = None,
        rename_fields: Mapping[str, str] | None = None,
    ):
        super().__init__(
            service_api,
            variables,
            per_page,
            omit_variables=omit_variables,
            omit_fragments=omit_fragments,
            omit_fields=omit_fields,
            rename_fields=rename_fields,
        )
        self._start = start

    @property
    def more(self) -> bool:
        return (conn := self.last_response) is None or conn.has_next

    @property
    def cursor(self) -> str | None:
        """An opaque cursor that marks the start of the next page to fetch.

        This value may be saved and passed as `start=` to a later paginated query
        to resume iteration from where this paginator left off.
        """
        return conn.next_cursor if (conn := self.last_response) else self._start

    @abstractmethod
    def _convert(self, node: _NodeT) -> _WandbT | Any:
        """Convert a parsed GraphQL node into the iterated object.

        If a falsey value is returned, it will be skipped during iteration.
        """
        raise NotImplementedError

    def convert_objects(self) -> Iterable[_WandbT]:
        # Default implementation. Subclasses can override this if if more complex
        # logic is needed, but ideally most shouldn't need to.
        if conn := self.last_response:
            yield from filter(None, map(self._convert, conn.nodes()))


class SizedRelayPaginator(RelayPaginator[_NodeT, _WandbT], Sized, ABC):
    """A Paginator for GQL nodes parsed via Pydantic, with a known total count."""

    last_response: Connection[_NodeT] | None

    FETCH_TOTAL_COUNT_ONCE: ClassVar[bool] = False
    """Whether to request `totalCount` with the first page only.

    The server recomputes the total for every request that selects it.
    Enable this only if the query's response model accepts a missing `totalCount`.
    """

    _total_count: int | None = None
    """The total count from the first page, if `FETCH_TOTAL_COUNT_ONCE` is set."""

    def _load_page(self) -> bool:
        if not super()._load_page():
            return False
        if (
            self.FETCH_TOTAL_COUNT_ONCE
            and self._total_count is None
            and (conn := self.last_response)
            and (total := conn.total_count) is not None
        ):
            self._total_count = total
            self._omit_fields = [*(self._omit_fields or ()), "totalCount"]
        return True

    def __len__(self) -> int:
        """Returns the total number of objects to expect."""
        # If the first page hasn't been fetched yet, do that first
        if self.last_response is None:
            self._load_page()
        if (conn := self.last_response) and (total := conn.total_count) is not None:
            return total
        if (total := self._total_count) is not None:
            return total
        raise NotImplementedError(f"{nameof(type(self))!r} doesn't provide length")
