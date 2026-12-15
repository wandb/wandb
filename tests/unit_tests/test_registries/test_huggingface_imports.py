from __future__ import annotations

import json
from typing import TYPE_CHECKING, Any, NamedTuple

from pytest import fixture, raises
from wandb.apis.public.api import Api
from wandb.errors.errors import CommError

if TYPE_CHECKING:
    from unittest.mock import MagicMock

    from pytest_mock import MockerFixture


def import_fragment_dict(
    state: str = "RUNNING",
    phase: str | None = "DOWNLOADING",
    events: list[dict[str, Any]] | None = None,
    **overrides: Any,
) -> dict[str, Any]:
    fragment: dict[str, Any] = {
        "__typename": "RegistryHuggingFaceImport",
        "id": "aW1wb3J0OjEyMw==",
        "state": state,
        "phase": phase,
        "errorCode": None,
        "errorMessage": None,
        "stats": None,
        "createdAt": "2026-01-01T00:00:00Z",
        "terminalAt": None,
        "hfRepoId": "org/model",
        "hfRequestedRevision": "main",
        "hfResolvedRevision": None,
        "entity": {"name": "my-team"},
        "project": {"name": "huggingface-imports"},
        "registryProject": {"name": "wandb-registry-my-registry"},
        "registryCollectionName": "my-collection",
        "artifact": None,
        "artifactRef": None,
        "registryRef": None,
        "events": {"edges": [{"node": e} for e in (events or [])]},
    }
    fragment.update(overrides)
    return fragment


class GQLStub(NamedTuple):
    """A GraphQL stub: `calls` records (query, variables); `payloads` is the
    response queue. An Exception payload is raised instead of parsed."""

    calls: list
    payloads: list


@fixture
def gql(service_api: MagicMock) -> GQLStub:
    stub = GQLStub(calls=[], payloads=[])

    def side_effect(query, variables=None, timeout=None, *, parse=json.loads, **kwargs):
        stub.calls.append((query, variables))
        payload = stub.payloads.pop(0)
        if isinstance(payload, BaseException):
            raise payload
        return parse(json.dumps(payload))

    service_api.execute_graphql.side_effect = side_effect
    return stub


@fixture
def service_api(mocker: MockerFixture) -> MagicMock:
    from wandb.apis.public.service_api import ServiceApi

    return mocker.Mock(spec=ServiceApi, _timeout=19)


@fixture
def api(service_api: MagicMock) -> Api:
    api = Api.__new__(Api)
    api._service_api = service_api
    api.settings = {"organization": "acme"}
    api._default_entity = "my-team"
    return api


class TestCheckHuggingFaceSource:
    def test_sends_variables_and_parses(self, api, service_api, gql):
        gql.payloads.append(
            {
                "organization": {
                    "registryHuggingFaceSource": {
                        "status": "OK",
                        "message": "ready",
                        "resolvedRevision": "abc123",
                        "sizeBytes": 42,
                        "files": [
                            {"path": "model.safetensors", "sizeBytes": 40},
                            {"path": "config.json", "sizeBytes": 2},
                        ],
                    }
                }
            }
        )

        source = api.check_huggingface_source(
            "org/model",
            revision="main",
            organization="acme",
            entity="my-team",
            token_secret_name="hf-token",
        )

        _, variables = gql.calls[0]
        assert variables == {
            "organization": "acme",
            "hfRepoId": "org/model",
            "hfRevision": "main",
            "hfTokenSecretName": "hf-token",
            "entityName": "my-team",
        }
        assert source.ok
        assert source.status == "OK"
        assert source.resolved_revision == "abc123"
        assert source.size_bytes == 42
        assert [f.path for f in source.files] == ["model.safetensors", "config.json"]

    def test_null_organization_raises(self, api, service_api, gql):
        gql.payloads.append({"organization": None})

        with raises(CommError, match="acme"):
            api.check_huggingface_source("org/model", organization="acme")


class TestHuggingFaceImports:
    def test_paginates(self, api, service_api, gql):
        gql.payloads.extend(
            [
                {
                    "organization": {
                        "registryHuggingFaceImports": {
                            "pageInfo": {"hasNextPage": True, "endCursor": "c1"},
                            "edges": [
                                {"node": import_fragment_dict(id="aW1wb3J0OjE=")}
                            ],
                        }
                    }
                },
                {
                    "organization": {
                        "registryHuggingFaceImports": {
                            "pageInfo": {"hasNextPage": False, "endCursor": "c2"},
                            "edges": [
                                {"node": import_fragment_dict(id="aW1wb3J0OjI=")}
                            ],
                        }
                    }
                },
            ]
        )

        imports = api.huggingface_imports(
            "acme", states=["RUNNING"], include_deleted=True, per_page=1
        )
        results = list(imports)

        assert [i.id for i in results] == ["aW1wb3J0OjE=", "aW1wb3J0OjI="]
        assert all(i.events == [] for i in results)
        _, vars1 = gql.calls[0]
        _, vars2 = gql.calls[1]
        assert vars1["states"] == ["RUNNING"]
        assert vars1["includeDeleted"] is True
        assert vars1["perPage"] == 1
        assert vars2["cursor"] == "c1"

    def test_failed_list_result_loads_details_once(self, api, gql):
        failed = import_fragment_dict(
            state="FAILED", errorCode="HF_TOKEN_INVALID", errorMessage="bad token"
        )
        row = {
            k: v
            for k, v in failed.items()
            if k not in ("events", "errorCode", "errorMessage")
        }
        gql.payloads.extend(
            [
                {
                    "organization": {
                        "registryHuggingFaceImports": {
                            "pageInfo": {"hasNextPage": False, "endCursor": None},
                            "edges": [{"node": row}],
                        }
                    }
                },
                {"registryHuggingFaceImport": failed},
            ]
        )

        imp = next(api.huggingface_imports("acme"))
        assert len(gql.calls) == 1
        assert "errorCode" not in gql.calls[0][0]
        assert "errorMessage" not in gql.calls[0][0]
        assert imp.error_code == "HF_TOKEN_INVALID"
        assert imp.error_message == "bad token"
        assert len(gql.calls) == 2
