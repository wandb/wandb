from __future__ import annotations

import itertools
import json
import re
from typing import TYPE_CHECKING, Any, NamedTuple

from pytest import fixture, mark, raises
from wandb.apis.public.api import Api
from wandb.apis.public.registries import (
    HuggingFaceImport,
    HuggingFaceImportError,
    Registry,
)
from wandb.errors.errors import CommError
from wandb.sdk.artifacts._generated import RegistryHuggingFaceImportFragment
from wandb.sdk.artifacts._generated.registry_hugging_face_import import (
    RegistryHuggingFaceImportRegistryHuggingFaceImport,
)
from wandb.sdk.artifacts.exceptions import WaitTimeoutError
from wandb.sdk.lib.service.service_connection import WandbApiFailedError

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
        "registryMembership": None,
        "events": {"edges": [{"node": e} for e in (events or [])]},
    }
    fragment.update(overrides)
    return fragment


def event(event_id: str, name: str = "progress", message: str | None = None) -> dict:
    return {
        "id": event_id,
        "time": "2026-01-01T00:00:00Z",
        "name": name,
        "message": message,
    }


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
        if isinstance(payload, Exception):
            raise payload
        return parse(json.dumps(payload))

    service_api.execute_graphql.side_effect = side_effect
    return stub


@fixture
def service_api(mocker: MockerFixture) -> MagicMock:
    from wandb.apis.public.service_api import ServiceApi

    return mocker.Mock(spec=ServiceApi)


@fixture
def api(service_api: MagicMock) -> Api:
    api = Api.__new__(Api)
    api._service_api = service_api
    api.settings = {"organization": "acme"}
    api._default_entity = "my-team"
    return api


@fixture
def registry(service_api: MagicMock) -> Registry:
    return Registry(
        service_api, organization="acme", entity="my-team", name="my-registry"
    )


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


class TestImportFromHuggingFace:
    @fixture(autouse=True)
    def entity_org(self, mocker: MockerFixture):
        lookup = mocker.patch(
            "wandb.apis.public.registries.registry.org_info_from_entity"
        )
        lookup.return_value.organization.name = "acme"
        return lookup

    @mark.parametrize(
        "exists,organization,message",
        [
            (False, None, "was not found or is not a team in organization 'acme'"),
            (True, None, "was not found or is not a team in organization 'acme'"),
            (True, "another-org", "my-team.*acme"),
        ],
    )
    def test_entity_in_another_org(
        self, registry, service_api, entity_org, exists, organization, message
    ):
        if not exists:
            entity_org.return_value = None
        elif organization is None:
            entity_org.return_value.organization = None
        else:
            entity_org.return_value.organization.name = organization

        with raises(ValueError, match=message):
            registry.import_from_huggingface(
                "org/model", entity="my-team", project="imports", collection="models"
            )

        service_api.execute_graphql.assert_not_called()

    def test_input_fields(self, registry, service_api, gql):
        gql.payloads.append(
            {
                "createRegistryHuggingFaceImport": {
                    "registryHuggingFaceImport": import_fragment_dict()
                }
            }
        )

        imported = registry.import_from_huggingface(
            "org/model",
            entity="my-team",
            project="huggingface-imports",
            collection="my-collection",
            revision="main",
            aliases=["prod"],
            file_paths=[],
            token_secret_name="hf-token",
        )

        _, variables = gql.calls[0]
        assert variables["input"] == {
            "entityName": "my-team",
            "projectName": "huggingface-imports",
            "hfRepoType": "MODEL",
            "hfRepoId": "org/model",
            "hfRevision": "main",
            "registry": {
                "registryName": "my-registry",
                "collectionName": "my-collection",
            },
            "aliases": ["prod"],
            "filePaths": [],
            "hfTokenSecretName": "hf-token",
            "idempotencyKey": variables["input"]["idempotencyKey"],
        }
        assert re.fullmatch(r"[0-9a-f]{32}", variables["input"]["idempotencyKey"])
        assert imported.events == []

    def test_mutation_failure_mentions_key(self, registry, service_api, gql):
        gql.payloads.append(WandbApiFailedError("server says no"))

        with raises(CommError, match="my-key"):
            registry.import_from_huggingface(
                "org/model",
                entity="my-team",
                project="huggingface-imports",
                collection="my-collection",
                idempotency_key="my-key",
            )

    def test_unusable_response_mentions_key(self, registry, service_api, gql):
        # The import may have been created, so the key must survive.
        gql.payloads.append({"createRegistryHuggingFaceImport": None})

        with raises(CommError, match="my-key"):
            registry.import_from_huggingface(
                "org/model",
                entity="my-team",
                project="huggingface-imports",
                collection="my-collection",
                idempotency_key="my-key",
            )


def make_import(service_api: MagicMock, **overrides: Any) -> HuggingFaceImport:
    fragment = RegistryHuggingFaceImportRegistryHuggingFaceImport.model_validate(
        import_fragment_dict(**overrides)
    )
    return HuggingFaceImport(service_api, fragment)


class TestWait:
    @mark.parametrize("poll_interval", [0, -1])
    def test_invalid_poll_interval(self, service_api, poll_interval):
        with raises(ValueError, match="poll_interval must be positive"):
            make_import(service_api).wait(poll_interval=poll_interval)

    def test_running_to_succeeded(self, service_api, gql, mocker: MockerFixture):
        mocker.patch("time.sleep")
        mocker.patch("time.monotonic")
        termlog = mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = HuggingFaceImport(
            service_api,
            RegistryHuggingFaceImportFragment.model_validate(import_fragment_dict()),
        )
        assert imp.events == []
        gql.payloads.extend(
            [
                # refresh() -> still RUNNING, with a new event
                {
                    "registryHuggingFaceImport": import_fragment_dict(
                        events=[event("e1", "started"), event("e2", "halfway")]
                    )
                },
                # refresh() -> SUCCEEDED
                {
                    "registryHuggingFaceImport": import_fragment_dict(
                        state="SUCCEEDED",
                        phase=None,
                        terminalAt="2026-01-01T00:01:00Z",
                        events=[event("e1", "started"), event("e2", "halfway")],
                    )
                },
            ]
        )

        assert imp.wait() is imp

        messages = [str(c.args[0]) for c in termlog.call_args_list]
        assert sum("DOWNLOADING" in m for m in messages) == 1
        assert sum("e2" not in m and "started" in m for m in messages) == 1
        assert sum("halfway" in m for m in messages) == 1

    def test_failed_raises(self, service_api, mocker: MockerFixture):
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = make_import(
            service_api,
            state="FAILED",
            errorCode="HF_TOKEN_INVALID",
            errorMessage="bad token",
        )

        with raises(HuggingFaceImportError, match="bad token") as exc_info:
            imp.wait()

        assert exc_info.value.state == "FAILED"
        assert exc_info.value.error_code == "HF_TOKEN_INVALID"

    def test_timeout(self, service_api, gql, mocker: MockerFixture):
        mocker.patch("time.sleep")
        mocker.patch("time.monotonic", side_effect=itertools.count(0, 10))
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = make_import(service_api)
        gql.payloads.append({"registryHuggingFaceImport": import_fragment_dict()})

        with raises(WaitTimeoutError):
            imp.wait(timeout=15.0)

    def test_finish_during_last_sleep(self, service_api, gql, mocker: MockerFixture):
        # A timeout shorter than the poll interval still gets one refresh at
        # the deadline, so an import that finished meanwhile is not reported
        # as timed out.
        sleep = mocker.patch("time.sleep")
        mocker.patch("time.monotonic", side_effect=[0.0, 0.0])
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = make_import(service_api)
        gql.payloads.append(
            {"registryHuggingFaceImport": import_fragment_dict(state="SUCCEEDED")}
        )

        assert imp.wait(timeout=1.0, poll_interval=5.0) is imp

        sleep.assert_called_once_with(1.0)

    def test_no_refresh_after_deadline(self, service_api, gql, mocker: MockerFixture):
        sleep = mocker.patch("time.sleep")
        mocker.patch("time.monotonic", side_effect=[0.0, 0.0, 1.0])
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = make_import(service_api)
        gql.payloads.append({"registryHuggingFaceImport": import_fragment_dict()})

        with raises(WaitTimeoutError):
            imp.wait(timeout=1.0, poll_interval=5.0)

        sleep.assert_called_once_with(1.0)
        assert len(gql.calls) == 1

    def test_keyboard_interrupt(self, service_api, mocker: MockerFixture):
        mocker.patch("time.sleep", side_effect=KeyboardInterrupt)
        mocker.patch("time.monotonic")
        termlog = mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = make_import(service_api)

        with raises(KeyboardInterrupt):
            imp.wait()

        messages = [str(c.args[0]) for c in termlog.call_args_list]
        assert any("huggingface_import" in m and "still running" in m for m in messages)

    def test_comm_error_logs_resume_hint(self, service_api, gql, mocker: MockerFixture):
        mocker.patch("time.sleep")
        mocker.patch("time.monotonic")
        termlog = mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = make_import(service_api)
        gql.payloads.append(CommError("connection lost"))

        with raises(CommError, match="connection lost"):
            imp.wait()

        messages = [str(c.args[0]) for c in termlog.call_args_list]
        assert any("huggingface_import" in m and "Lost contact" in m for m in messages)

    def test_plain_fragment_loads_events(self, service_api, gql, mocker: MockerFixture):
        mocker.patch("time.sleep")
        mocker.patch("time.monotonic")
        termlog = mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = HuggingFaceImport(
            service_api,
            RegistryHuggingFaceImportFragment.model_validate(
                import_fragment_dict(state="SUCCEEDED", phase=None)
            ),
        )
        assert imp.events == []
        gql.payloads.append(
            {
                "registryHuggingFaceImport": import_fragment_dict(
                    state="SUCCEEDED",
                    phase=None,
                    events=[event("e1", "done", "all files imported")],
                )
            }
        )

        assert imp.wait() is imp

        assert len(gql.calls) == 1
        messages = [str(c.args[0]) for c in termlog.call_args_list]
        assert any("all files imported" in m for m in messages)

    def test_done_single_import_no_refresh(self, service_api, mocker: MockerFixture):
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = make_import(service_api, state="SUCCEEDED", phase=None)

        assert imp.wait() is imp

        service_api.execute_graphql.assert_not_called()

    def test_plain_fragment_timeout_no_refresh(
        self, service_api, mocker: MockerFixture
    ):
        mocker.patch("time.sleep")
        mocker.patch("time.monotonic", side_effect=itertools.count(0, 10))
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = HuggingFaceImport(
            service_api,
            RegistryHuggingFaceImportFragment.model_validate(import_fragment_dict()),
        )
        assert imp.events == []

        with raises(WaitTimeoutError):
            imp.wait(timeout=0)

        service_api.execute_graphql.assert_not_called()

    def test_done_plain_fragment_expired_deadline(
        self, service_api, mocker: MockerFixture
    ):
        mocker.patch("time.sleep")
        mocker.patch("time.monotonic", side_effect=itertools.count(0, 10))
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = HuggingFaceImport(
            service_api,
            RegistryHuggingFaceImportFragment.model_validate(
                import_fragment_dict(state="SUCCEEDED", phase=None)
            ),
        )
        assert imp.events == []

        assert imp.wait(timeout=0) is imp

        service_api.execute_graphql.assert_not_called()

    def test_done_plain_fragment_refresh_fails(
        self, service_api, gql, mocker: MockerFixture
    ):
        mocker.patch("time.sleep")
        mocker.patch("time.monotonic")
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = HuggingFaceImport(
            service_api,
            RegistryHuggingFaceImportFragment.model_validate(
                import_fragment_dict(state="SUCCEEDED", phase=None)
            ),
        )
        assert imp.events == []
        gql.payloads.append(CommError("connection lost"))

        assert imp.wait() is imp

        assert len(gql.calls) == 1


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


class TestArtifactAccessors:
    @mark.parametrize(
        "membership,expected_path",
        [
            (None, ("acme", "wandb-registry-my-registry", "my-collection:v0")),
            (
                {
                    "versionIndex": 0,
                    "artifactCollection": {
                        "__typename": "ArtifactPortfolio",
                        "name": "renamed-collection",
                        "project": {
                            "name": "wandb-registry-renamed",
                            "entity": {"name": "acme"},
                        },
                    },
                },
                ("acme", "wandb-registry-renamed", "renamed-collection:v0"),
            ),
        ],
    )
    def test_registry_artifact_parses_ref(
        self, service_api, mocker: MockerFixture, membership, expected_path
    ):
        from wandb.sdk.artifacts._generated import REGISTRY_HUGGING_FACE_IMPORT_GQL
        from wandb.sdk.artifacts.artifact import Artifact

        assert "artifactCollection { __typename" in " ".join(
            REGISTRY_HUGGING_FACE_IMPORT_GQL.split()
        )
        artifact_id = "aXJ0aWZhY3Q6MTIz"
        link = mocker.Mock(spec=Artifact)
        link.source_entity = "my-team"
        link.source_project = "huggingface-imports"
        link.source_name = "org-model:v2"
        link.is_link = True
        source = mocker.Mock(spec=Artifact)
        artifact_instance_cache = mocker.patch(
            "wandb.sdk.artifacts.artifact.artifact_instance_cache", {}
        )

        def fetch_membership(*, path, service_api):
            artifact = source if path.project == "huggingface-imports" else link
            artifact_instance_cache[artifact_id] = artifact
            return artifact

        from_name = mocker.patch.object(
            Artifact, "_from_name", side_effect=fetch_membership
        )
        imp = make_import(
            service_api,
            artifact={"id": artifact_id},
            registryRef="acme/wandb-registry-my-registry/my-collection:v0",
            registryMembership=membership,
        )

        assert imp.registry_artifact() is link

        path = from_name.call_args.kwargs["path"]
        assert (path.prefix, path.project, path.name) == expected_path

        assert imp.artifact() is source
        path = from_name.call_args.kwargs["path"]
        assert (path.prefix, path.project, path.name) == (
            "my-team",
            "huggingface-imports",
            "org-model:v2",
        )
        service_api.execute_graphql.assert_not_called()

    def test_registry_artifact_bad_ref(self, service_api):
        imp = make_import(service_api, registryRef="just-a-name:v0")

        with raises(ValueError, match="Unexpected registry ref 'just-a-name:v0'"):
            imp.registry_artifact()
