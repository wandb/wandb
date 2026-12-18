from __future__ import annotations

import json
from collections.abc import Callable
from typing import TYPE_CHECKING, Any

from pytest import fixture, mark
from wandb.apis.paginator import SizedRelayPaginator
from wandb.apis.public.artifacts import ArtifactCollections, ProjectArtifactCollections
from wandb.apis.public.registries.registries_search import Collections

if TYPE_CHECKING:
    from unittest.mock import MagicMock

    from pytest_mock import MockerFixture

TOTAL = 123


def _artifact_type_response(conn: dict[str, Any]) -> dict[str, Any]:
    return {"project": {"artifactType": {"artifactCollections": conn}}}


def _project_response(conn: dict[str, Any]) -> dict[str, Any]:
    return {"project": {"artifactCollections": conn}}


def _registry_response(conn: dict[str, Any]) -> dict[str, Any]:
    return {"organization": {"orgEntity": {"name": "org", "artifactCollections": conn}}}


PAGINATORS: list[tuple[Callable[[MagicMock], SizedRelayPaginator], Callable]] = [
    (
        lambda api: ArtifactCollections(api, "entity", "project", "model"),
        _artifact_type_response,
    ),
    (
        lambda api: ProjectArtifactCollections(api, "entity", "project"),
        _project_response,
    ),
    (lambda api: Collections(api, "org"), _registry_response),
]


@fixture
def service_api(mocker: MockerFixture) -> MagicMock:
    from wandb.apis.public.service_api import ServiceApi

    mock = mocker.Mock(spec=ServiceApi)
    mock.feature_enabled.return_value = True
    return mock


def _serve_pages(service_api: MagicMock, wrap: Callable, num_pages: int) -> list:
    """Serve empty pages, returning the `omit_fields` passed with each request."""
    omitted: list = []

    def execute_graphql(query, *, variables, parse, omit_fields=None, **_):
        omitted.append(set(omit_fields or ()))
        page = len(omitted)
        conn: dict[str, Any] = {
            "pageInfo": {
                "endCursor": f"cursor-{page}",
                "hasNextPage": page < num_pages,
            },
            "edges": [],
        }
        if "totalCount" not in (omit_fields or ()):
            conn["totalCount"] = TOTAL
        return parse(json.dumps(wrap(conn)))

    service_api.execute_graphql.side_effect = execute_graphql
    return omitted


@mark.parametrize(("make_paginator", "wrap"), PAGINATORS)
def test_total_count_requested_on_first_page_only(
    service_api: MagicMock, make_paginator, wrap
):
    omitted = _serve_pages(service_api, wrap, num_pages=3)
    paginator = make_paginator(service_api)

    assert len(paginator) == TOTAL
    while paginator._load_page():
        assert len(paginator) == TOTAL

    assert omitted == [set(), {"totalCount"}, {"totalCount"}]
    assert service_api.execute_graphql.call_count == 3


@mark.parametrize(("make_paginator", "wrap"), PAGINATORS)
def test_len_after_later_pages_does_not_refetch(
    service_api: MagicMock, make_paginator, wrap
):
    _serve_pages(service_api, wrap, num_pages=2)
    paginator = make_paginator(service_api)

    paginator._load_page()
    paginator._load_page()

    assert paginator.last_response.total_count is None
    assert len(paginator) == TOTAL
    assert service_api.execute_graphql.call_count == 2


def test_registry_collections_iterates_through_empty_pages(service_api: MagicMock):
    omitted = _serve_pages(service_api, _registry_response, num_pages=3)

    assert list(Collections(service_api, "org")) == []
    assert omitted == [set(), {"totalCount"}, {"totalCount"}]
