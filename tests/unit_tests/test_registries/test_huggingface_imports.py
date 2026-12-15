from __future__ import annotations

import itertools
import json
import pickle
import re
from typing import TYPE_CHECKING, Any

from pytest import fixture, mark, raises
from tests.fixtures.huggingface import import_fragment_dict
from wandb import Settings
from wandb.apis.public import HuggingFaceImportCreationError
from wandb.apis.public.registries import (
    HuggingFaceImport,
    HuggingFaceImportError,
    Registry,
)
from wandb.apis.public.service_api import ServiceApi
from wandb.errors.errors import CommError
from wandb.sdk.artifacts._generated import RegistryHuggingFaceImportFragment
from wandb.sdk.artifacts._generated.registry_hugging_face_import import (
    RegistryHuggingFaceImportRegistryHuggingFaceImport,
)
from wandb.sdk.artifacts.artifact import Artifact
from wandb.sdk.artifacts.exceptions import WaitTimeoutError
from wandb.sdk.lib.service.service_connection import WandbApiFailedError
from wandb.sdk.mailbox import MailboxClosedError

if TYPE_CHECKING:
    from pytest_mock import MockerFixture


def event(event_id: str, name: str = "progress", message: str | None = None) -> dict:
    return {
        "id": event_id,
        "time": "2026-01-01T00:00:00Z",
        "name": name,
        "message": message,
    }


@fixture
def service_api(mocker):
    service = ServiceApi(Settings(), timeout=19)
    mocker.patch.object(service, "feature_enabled", return_value=False)
    mocker.patch.object(service, "execute_graphql")
    return service


@fixture
def gql(service_api):
    payloads = []

    def respond(query, variables=None, timeout=None, *, parse=json.loads, **kwargs):
        payload = payloads.pop(0)
        if isinstance(payload, BaseException):
            raise payload
        return parse(json.dumps(payload))

    service_api.execute_graphql.side_effect = respond
    return payloads


@fixture
def registry(service_api: ServiceApi) -> Registry:
    return Registry(
        service_api, organization="acme", entity="acme-org", name="my-registry"
    )


class TestImportFromHuggingFace:
    @fixture(autouse=True)
    def entity_org(self, gql):
        gql.append(
            {
                "entity": {
                    "name": "my-team",
                    "organization": {"name": "acme", "orgEntity": {"name": "acme-org"}},
                    "user": None,
                }
            }
        )

    @mark.parametrize(
        "entity,message",
        [
            (None, "was not found or is not a team"),
            (
                {"name": "my-team", "organization": None, "user": None},
                "was not found or is not a team",
            ),
            (
                {
                    "name": "My-Team",
                    "organization": {"name": "acme", "orgEntity": {"name": "My-Team"}},
                    "user": None,
                },
                "was not found or is not a team",
            ),
            (
                {
                    "name": "my-team",
                    "organization": {"name": "acme", "orgEntity": None},
                    "user": None,
                },
                "was not found or is not a team",
            ),
            (
                {
                    "name": "my-team",
                    "organization": {
                        "name": "acme",
                        "orgEntity": {"name": "other-org"},
                    },
                    "user": None,
                },
                "does not belong to registry organization",
            ),
        ],
    )
    def test_entity_checked_again_on_retry(
        self, registry, service_api, gql, entity, message
    ):
        gql.insert(0, {"entity": entity})
        gql.append(
            {
                "createRegistryHuggingFaceImport": {
                    "registryHuggingFaceImport": import_fragment_dict()
                }
            }
        )
        kwargs = dict(entity="my-team", project="imports", collection="models")
        with raises(ValueError, match=message):
            registry.import_from_huggingface("org/model", **kwargs)

        assert service_api.execute_graphql.call_count == 1
        assert (
            registry.import_from_huggingface("org/model", **kwargs).state == "RUNNING"
        )
        assert (
            service_api.execute_graphql.call_args_list[0]
            == service_api.execute_graphql.call_args_list[1]
        )

    @mark.parametrize("org_name", ["acme", "renamed-acme"])
    def test_input_fields(self, registry, service_api, gql, org_name):
        gql[0]["entity"]["organization"]["name"] = org_name
        gql.append(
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

        variables = service_api.execute_graphql.call_args.kwargs["variables"]
        assert variables["input"] == {
            "entityName": "my-team",
            "projectName": "huggingface-imports",
            "hfRepoType": "MODEL",
            "hfRepoId": "org/model",
            "hfRevision": "main",
            "registry": {
                "registryName": "wandb-registry-my-registry",
                "collectionName": "my-collection",
            },
            "aliases": ["prod"],
            "filePaths": [],
            "hfTokenSecretName": "hf-token",
            "idempotencyKey": variables["input"]["idempotencyKey"],
        }
        assert re.fullmatch(r"[0-9a-f]{32}", variables["input"]["idempotencyKey"])
        assert imported.events == []

    @mark.parametrize("name", ["model", "wandb-registry-model"])
    def test_saved_registry_project(self, service_api, gql, name):
        registry = Registry(
            service_api, organization="acme", entity="acme-org", name=name
        )
        registry.name = "unsaved"
        gql.append(
            {
                "createRegistryHuggingFaceImport": {
                    "registryHuggingFaceImport": import_fragment_dict()
                }
            }
        )
        registry.import_from_huggingface(
            "org/model", entity="my-team", project="imports", collection="models"
        )
        assert (
            service_api.execute_graphql.call_args.kwargs["variables"]["input"][
                "registry"
            ]["registryName"]
            == f"wandb-registry-{name}"
        )

    def test_mutation_failure_mentions_key(self, registry, service_api, gql):
        failure = WandbApiFailedError("server says no")
        gql.append(failure)

        with raises(CommError, match="my-key") as exc:
            registry.import_from_huggingface(
                "org/model",
                entity="my-team",
                project="huggingface-imports",
                collection="my-collection",
                idempotency_key="my-key",
            )

        assert exc.value.__cause__ is failure
        assert isinstance(exc.value, HuggingFaceImportCreationError)
        assert exc.value.idempotency_key == "my-key"
        restored = pickle.loads(pickle.dumps(exc.value))
        assert isinstance(restored, HuggingFaceImportCreationError)
        assert restored.idempotency_key == "my-key"
        assert str(restored) == str(exc.value)

    def test_generated_key_survives_parse_failure(self, registry, service_api, gql):
        gql.append({"createRegistryHuggingFaceImport": {}})

        with raises(HuggingFaceImportCreationError) as exc:
            registry.import_from_huggingface(
                "org/model", entity="my-team", project="imports", collection="models"
            )

        key = service_api.execute_graphql.call_args.kwargs["variables"]["input"][
            "idempotencyKey"
        ]
        assert f"idempotency_key={key!r}" in str(exc.value)
        assert exc.value.idempotency_key == key

    @mark.parametrize("silent", [False, True])
    def test_interrupted_create_preserves_key(
        self, registry, service_api, gql, silent, monkeypatch, capsys
    ):
        from wandb.errors import term

        monkeypatch.setattr(term, "_silent", silent)
        monkeypatch.setattr(term, "_show_info", True)
        monkeypatch.setattr(term, "_logger", None)
        interrupt = KeyboardInterrupt()
        gql.append(interrupt)

        with raises(KeyboardInterrupt) as exc:
            registry.import_from_huggingface(
                "org/model", entity="my-team", project="imports", collection="models"
            )

        key = service_api.execute_graphql.call_args.kwargs["variables"]["input"][
            "idempotencyKey"
        ]
        assert exc.value is interrupt
        assert f"Retry with idempotency_key={key!r}" in str(exc.value)
        assert exc.value.idempotency_key == key
        assert (key in capsys.readouterr().err) is not silent

    def test_unusable_response_mentions_key(self, registry, service_api, gql):
        # The import may have been created, so the key must survive.
        gql.append({"createRegistryHuggingFaceImport": None})

        with raises(HuggingFaceImportCreationError, match="my-key") as exc:
            registry.import_from_huggingface(
                "org/model",
                entity="my-team",
                project="huggingface-imports",
                collection="my-collection",
                idempotency_key="my-key",
            )
        assert exc.value.idempotency_key == "my-key"


def make_import(service_api: ServiceApi, **overrides: Any) -> HuggingFaceImport:
    fragment = RegistryHuggingFaceImportRegistryHuggingFaceImport.model_validate(
        import_fragment_dict(**overrides)
    )
    return HuggingFaceImport(service_api, fragment)


class TestWait:
    @mark.parametrize("poll_interval", [0, -1])
    def test_invalid_poll_interval(self, service_api, poll_interval):
        with raises(ValueError, match="poll_interval must be positive"):
            make_import(service_api).wait(poll_interval=poll_interval)

    @mark.parametrize("argument", ["poll_interval", "timeout"])
    @mark.parametrize("value", [float("nan"), float("inf"), -float("inf")])
    def test_nonfinite_timing(self, service_api, argument, value):
        with raises(ValueError, match=argument):
            make_import(service_api).wait(**{argument: value})
        service_api.execute_graphql.assert_not_called()

    @mark.parametrize("debug", ["true", "false"])
    def test_active_poll_timeout(self, service_api, gql, monkeypatch, mocker, debug):
        monkeypatch.setenv("WANDB_DEBUG", debug)
        mocker.patch("time.monotonic", side_effect=[0.0, 0.0, 0.0, 0.1])
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        gql.append(WandbApiFailedError("request timed out"))
        with raises(WaitTimeoutError):
            make_import(service_api).wait(timeout=0.1)

    def test_running_to_succeeded(self, service_api, gql, mocker: MockerFixture):
        mocker.patch("time.sleep")
        mocker.patch("time.monotonic")
        termlog = mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = HuggingFaceImport(
            service_api,
            RegistryHuggingFaceImportFragment.model_validate(import_fragment_dict()),
        )
        assert imp.events == []
        gql.extend(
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
        restored = pickle.loads(pickle.dumps(exc_info.value))
        assert isinstance(restored, HuggingFaceImportError)
        assert restored.import_id == imp.id
        assert restored.state == "FAILED"
        assert restored.error_code == "HF_TOKEN_INVALID"
        assert restored.error_message == "bad token"
        assert str(restored) == str(exc_info.value)

    def test_timeout(self, service_api, gql, mocker: MockerFixture):
        mocker.patch("time.sleep")
        mocker.patch("time.monotonic", side_effect=itertools.count(0, 10))
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = make_import(service_api)
        gql.append({"registryHuggingFaceImport": import_fragment_dict()})

        with raises(WaitTimeoutError):
            imp.wait(timeout=15.0)

    def test_poll_uses_remaining_budget(self, service_api, gql, mocker: MockerFixture):
        mocker.patch("time.sleep")
        mocker.patch("time.monotonic", side_effect=[0.0, 0.0, 0.75, 0.9])
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = make_import(service_api)
        gql.append(
            {"registryHuggingFaceImport": import_fragment_dict(state="SUCCEEDED")}
        )

        assert imp.wait(timeout=1.0, poll_interval=0.5) is imp
        assert service_api.execute_graphql.call_args.kwargs["timeout"] == 0.25

    @mark.parametrize("timeout", [1.0, 5.0])
    def test_short_wait_polls_immediately(
        self, service_api, gql, timeout, mocker: MockerFixture
    ):
        sleep = mocker.patch("time.sleep")
        mocker.patch("time.monotonic", return_value=0.0)
        imp = make_import(service_api)
        gql.append(
            {"registryHuggingFaceImport": import_fragment_dict(state="SUCCEEDED")}
        )

        assert imp.wait(timeout=timeout) is imp
        sleep.assert_not_called()
        assert service_api.execute_graphql.call_args.kwargs["timeout"] == timeout

    @mark.parametrize("state", ["SUCCEEDED", "FAILED", "STOPPED"])
    def test_terminal_response_just_after_deadline(
        self, service_api, gql, state, mocker: MockerFixture
    ):
        mocker.patch("time.monotonic", side_effect=[0.0, 0.0, 0.0, 1.01])
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = make_import(service_api)
        gql.append({"registryHuggingFaceImport": import_fragment_dict(state=state)})

        if state == "SUCCEEDED":
            assert imp.wait(timeout=1.0) is imp
        else:
            with raises(HuggingFaceImportError) as exc:
                imp.wait(timeout=1.0)
            assert exc.value.state == state
        assert service_api.execute_graphql.call_count == 1

    @mark.parametrize("wake", [1.0, 11.0])
    def test_no_refresh_after_deadline(self, service_api, wake, mocker: MockerFixture):
        sleep = mocker.patch("time.sleep")
        mocker.patch("time.monotonic", side_effect=[0.0, 0.0, wake])
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = make_import(service_api)

        with raises(WaitTimeoutError):
            imp.wait(timeout=1.0, poll_interval=0.5)

        sleep.assert_called_once_with(0.5)
        service_api.execute_graphql.assert_not_called()

    def test_keyboard_interrupt(self, service_api, mocker: MockerFixture):
        mocker.patch("time.sleep", side_effect=KeyboardInterrupt)
        mocker.patch("time.monotonic")
        termlog = mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = make_import(service_api)

        with raises(KeyboardInterrupt):
            imp.wait()

        messages = [str(c.args[0]) for c in termlog.call_args_list]
        assert any(
            f"api.huggingface_import({imp.id!r}).wait()" in m
            and "same API client" in m
            and "still running" in m
            for m in messages
        )

    def test_comm_error_logs_resume_hint(self, service_api, gql, mocker: MockerFixture):
        mocker.patch("time.sleep")
        mocker.patch("time.monotonic")
        termlog = mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = make_import(service_api)
        gql.append(CommError("connection lost"))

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
        gql.append(
            {
                "registryHuggingFaceImport": import_fragment_dict(
                    state="SUCCEEDED",
                    phase=None,
                    events=[event("e1", "done", "all files imported")],
                )
            }
        )

        mocker.patch("time.monotonic", side_effect=[0.0, 0.25, 0.5])
        assert imp.wait(timeout=1.0) is imp

        assert service_api.execute_graphql.call_args.kwargs["timeout"] == 0.75
        assert service_api.execute_graphql.call_count == 1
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

    @mark.parametrize("state", ["SUCCEEDED", "FAILED"])
    @mark.parametrize(
        "debug,error",
        [
            ("false", WandbApiFailedError),
            ("true", WandbApiFailedError),
            ("true", MailboxClosedError),
        ],
    )
    def test_done_plain_fragment_refresh_fails(
        self, service_api, gql, state, debug, error, monkeypatch, mocker: MockerFixture
    ):
        monkeypatch.setenv("WANDB_DEBUG", debug)
        mocker.patch("time.sleep")
        mocker.patch("time.monotonic")
        mocker.patch("wandb.apis.public.registries.huggingface.termlog")
        imp = HuggingFaceImport(
            service_api,
            RegistryHuggingFaceImportFragment.model_validate(
                import_fragment_dict(state=state, phase=None)
            ),
        )
        assert imp.events == []
        gql.append(error("connection lost"))

        if state == "FAILED":
            with raises(HuggingFaceImportError):
                imp.wait()
        else:
            assert imp.wait() is imp

        assert service_api.execute_graphql.call_count == 1


class TestArtifactAccessors:
    @fixture
    def membership(self):
        project = {
            "id": "UHJvamVjdDox",
            "internalId": "1",
            "name": "imports",
            "entity": {"name": "my-team"},
        }
        source = {
            "id": "YXJ0aWZhY3Q6MTIz",
            "artifactSequence": {"name": "model", "project": project},
            "versionIndex": 2,
            "artifactType": {"name": "model"},
            "description": None,
            "metadata": "{}",
            "ttlDurationSeconds": -2,
            "ttlIsInherited": False,
            "tags": [],
            "historyStep": None,
            "state": "COMMITTED",
            "size": 1,
            "digest": "digest",
            "commitHash": None,
            "fileCount": 1,
            "createdAt": "2026-01-01T00:00:00Z",
            "updatedAt": None,
        }
        return {
            "id": "bWVtYmVyc2hpcDox",
            "versionIndex": 0,
            "createdAt": source["createdAt"],
            "artifactCollection": {
                "__typename": "ArtifactPortfolio",
                "id": "original-portfolio",
                "name": "renamed",
                "project": {
                    **project,
                    "name": "wandb-registry-renamed",
                    "entity": {"name": "acme"},
                },
            },
            "artifact": source,
        }

    def test_live_link_and_source_use_import_client(
        self, service_api, gql, membership, mocker: MockerFixture
    ):
        source = membership["artifact"]
        gql.extend(
            [
                {"registryHuggingFaceImport": {"registryMembership": membership}},
                {"artifact": source},
                {"artifact": source},
                {"artifact": source},
            ]
        )
        mocker.patch("wandb.sdk.artifacts.artifact.artifact_instance_cache", {})
        imp = make_import(
            service_api,
            artifact={"id": source["id"]},
            registryRef="acme/wandb-registry-old/reused:v0",
        )
        link = imp.registry_artifact()
        assert service_api.execute_graphql.call_args_list[0].kwargs["variables"] == {
            "id": imp.id
        }
        assert link.is_link and link.name == "renamed:v0"
        assert link.project == "wandb-registry-renamed"

        artifact = imp.artifact()
        assert not artifact.is_link and artifact.name == "model:v2"
        assert Artifact._from_id(source["id"], service_api) is artifact
        other = mocker.Mock()
        other.execute_graphql.side_effect = service_api.execute_graphql.side_effect
        second = make_import(other, artifact={"id": source["id"]}).artifact()
        assert second._service_api is other
        assert second.id == artifact.id
        again = Artifact._from_id(source["id"], service_api)
        assert again is not None and again._service_api is service_api

    @mark.parametrize("aliases", [["latest", "prod"], []])
    def test_reused_portfolio_name_does_not_redirect_writes(
        self, service_api, gql, membership, aliases
    ):
        membership["aliases"] = [{"id": "alias-1", "alias": "latest"}]
        gql.append({"registryHuggingFaceImport": {"registryMembership": membership}})
        link = make_import(service_api).registry_artifact()
        assert link.aliases == ["latest"]

        # The old name and version now refer to a second link to the same source.
        replacement = {
            "__typename": "ArtifactPortfolio",
            "id": "replacement-portfolio",
            "artifactMembership": {
                "id": "replacement-membership",
                "artifact": {"id": membership["artifact"]["id"]},
            },
        }
        gql.append({"project": {"artifactCollection": replacement}})
        link.aliases = aliases
        with raises(CommError, match="Could not verify artifact membership"):
            link.save()
        assert service_api.execute_graphql.call_count == 2
        assert "ArtifactAliasTarget" in service_api.execute_graphql.call_args.args[0]

        gql.append(
            {
                "artifactCollection": {
                    "__typename": "ArtifactPortfolio",
                    "artifactMembership": {
                        "id": membership["id"],
                        "artifact": {"id": membership["artifact"]["id"]},
                    },
                }
            }
        )
        gql.append({"result": {"success": True}})
        link.unlink()
        assert service_api.execute_graphql.call_count == 4
        assert "UnlinkArtifact" in service_api.execute_graphql.call_args.args[0]
        assert service_api.execute_graphql.call_args.kwargs["variables"]["input"] == {
            "artifactID": membership["artifact"]["id"],
            "artifactPortfolioID": "original-portfolio",
        }

    def test_missing_membership_never_uses_snapshot(self, service_api, gql):
        imp = make_import(service_api, registryRef="acme/wandb-registry-old/reused:v0")
        gql.append({"registryHuggingFaceImport": {"registryMembership": None}})

        assert imp.registry_artifact() is None
        assert service_api.execute_graphql.call_count == 1
