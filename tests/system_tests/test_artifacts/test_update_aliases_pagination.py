"""Tests for lazy membership-aliases pagination in `Artifact._update()`.

`UpdateArtifact` can return `artifactMembership` directly. Its aliases are
fetched only when requested, through the paginated connection, mirroring the
`ArtifactMembershipByName` pagination covered in
`tests/unit_tests/test_artifacts/test_artifact_from_name.py`. This test uses
the real create/commit/save flow against the local test backend and stubs
the feature flags, update response and alias operations.
"""

from __future__ import annotations

from typing import TYPE_CHECKING, Any

import pytest
import wandb
from wandb.sdk.artifacts._generated import ArtifactMembershipFragment
from wandb.sdk.artifacts._validators import FullArtifactPath
from wandb.sdk.artifacts.artifact import Artifact

if TYPE_CHECKING:
    from tests.fixtures.wandb_backend_spy import WandbBackendSpy
    from tests.fixtures.wandb_backend_spy.gql_match import Constant

PORTFOLIO_PROJECT = "portfolio-project"
PORTFOLIO_COLLECTION = "portfolio-collection"
PORTFOLIO_MEMBERSHIP_ID = f"membership-{PORTFOLIO_PROJECT}-{PORTFOLIO_COLLECTION}"


def _project_dict(*, entity: str, project: str) -> dict[str, Any]:
    return {
        "id": "project-id",
        "internalId": "1",
        "name": project,
        "entity": {"name": entity},
    }


def _artifact_dict(artifact: Artifact) -> dict[str, Any]:
    return {
        "id": artifact.id,
        "artifactSequence": {
            "name": artifact.name.split(":")[0],
            "project": _project_dict(entity=artifact.entity, project=artifact.project),
        },
        "versionIndex": 0,
        "artifactType": {"name": "dataset"},
        "description": None,
        "metadata": None,
        "ttlDurationSeconds": -1,
        "ttlIsInherited": True,
        "tags": [],
        "historyStep": None,
        "state": "COMMITTED",
        "size": 0,
        "digest": "abc123",
        "commitHash": None,
        "fileCount": 0,
        "createdAt": "2026-01-01T00:00:00Z",
        "updatedAt": None,
    }


def _membership_dict(
    artifact: Artifact, *, project: str, collection: str, version_index: int
) -> dict[str, Any]:
    return {
        "id": f"membership-{project}-{collection}",
        "versionIndex": version_index,
        "createdAt": "2026-01-01T00:00:00Z",
        "artifactCollection": {
            "__typename": "ArtifactPortfolio"
            if project == PORTFOLIO_PROJECT
            else "ArtifactSequence",
            "id": f"collection-{project}-{collection}",
            "name": collection,
            "project": _project_dict(entity=artifact.entity, project=project),
        },
        "artifact": _artifact_dict(artifact),
    }


def _source_membership_dict(artifact: Artifact, *, version_index: int):
    return _membership_dict(
        artifact,
        project=artifact.project,
        collection=artifact.name.split(":")[0],
        version_index=version_index,
    )


def _stub(spy: WandbBackendSpy, operation: str, data: dict[str, Any]) -> Constant:
    responder = spy.gql.Constant(content={"data": data})
    spy.stub_gql(spy.gql.Matcher(operation=operation), responder)
    return responder


def _stub_update(
    spy: WandbBackendSpy, artifact: Artifact, membership: dict[str, Any] | None
) -> Constant:
    return _stub(
        spy,
        "UpdateArtifact",
        {
            "result": {
                "artifact": _artifact_dict(artifact),
                "artifactMembership": membership,
            }
        },
    )


def _stub_alias_page(
    spy: WandbBackendSpy, aliases: list[str], *, membership_id: str
) -> Constant:
    connection = {
        "pageInfo": {"hasNextPage": False, "endCursor": None},
        "edges": [{"node": {"id": f"alias-{a}", "alias": a}} for a in aliases],
    }
    return _stub(
        spy,
        "ArtifactMembershipAliases",
        {
            "project": {
                "artifactCollectionMembership": {
                    "id": membership_id,
                    "aliasesConnection": connection,
                }
            }
        },
    )


@pytest.fixture
def pagination_enabled() -> bool:
    return True


@pytest.fixture
def logged_artifact(
    user, wandb_backend_spy: WandbBackendSpy, pagination_enabled: bool
) -> Artifact:
    # `feature_enabled()` caches the server's feature map for the sidecar's
    # lifetime, keyed by whichever call triggers the first load -- stub
    # before anything can trigger that, not right before `.save()`.
    features = {
        "ARTIFACT_MEMBERSHIP_ON_ARTIFACT_PAYLOAD": True,
        "ARTIFACT_MEMBERSHIP_ALIASES_PAGINATION": pagination_enabled,
    }
    _stub(
        wandb_backend_spy,
        "ServerFeaturesQuery",
        {
            "serverInfo": {
                "features": [
                    {"name": name, "isEnabled": enabled}
                    for name, enabled in features.items()
                ]
            }
        },
    )

    with wandb.init() as run:
        artifact = wandb.Artifact("update-aliases-pagination", type="dataset")
        with artifact.new_file("x.txt", "w") as f:
            f.write("hello")
        run.log_artifact(artifact)
        artifact.wait()
    return artifact


@pytest.fixture
def linked_artifact(
    logged_artifact: Artifact, wandb_backend_spy: WandbBackendSpy
) -> Artifact:
    """A link to `logged_artifact` at `v7` in a separate portfolio."""
    _stub(wandb_backend_spy, "IsProjectReadOnly", {"project": {"readOnly": False}})
    membership = ArtifactMembershipFragment.model_validate(
        _membership_dict(
            logged_artifact,
            project=PORTFOLIO_PROJECT,
            collection=PORTFOLIO_COLLECTION,
            version_index=7,
        )
    )
    path = FullArtifactPath(
        prefix=logged_artifact.entity,
        project=PORTFOLIO_PROJECT,
        name=f"{PORTFOLIO_COLLECTION}:v7",
    )
    return Artifact._from_attrs(
        path,
        membership.artifact,
        logged_artifact._get_service_api(),
        membership=membership,
    )


def test_update_defers_membership_aliases(
    logged_artifact: Artifact, wandb_backend_spy: WandbBackendSpy
):
    artifact = logged_artifact
    membership = _source_membership_dict(artifact, version_index=5)
    update_response = _stub_update(wandb_backend_spy, artifact, membership)
    aliases_response = _stub_alias_page(
        wandb_backend_spy, ["first", "second"], membership_id=membership["id"]
    )
    # As if fetched from a paginated membership whose aliases were never read.
    artifact._aliases = artifact._saved_aliases = None

    artifact.description = "updated description"
    artifact.save()

    sent_query = update_response.requests[0].query
    assert "aliases @include(if: true)" not in sent_query
    assert "$includeAliases" not in sent_query
    assert artifact.version == "v5"
    assert aliases_response.total_calls == 0
    assert set(artifact.aliases) == {"first", "second"}
    assert aliases_response.total_calls == 1


@pytest.mark.parametrize("returns_membership", [True, False])
def test_update_keeps_loaded_aliases(
    logged_artifact: Artifact,
    wandb_backend_spy: WandbBackendSpy,
    returns_membership: bool,
):
    artifact = logged_artifact
    membership = _source_membership_dict(artifact, version_index=0)
    update_response = _stub_update(
        wandb_backend_spy, artifact, membership if returns_membership else None
    )
    aliases_response = _stub_alias_page(
        wandb_backend_spy, ["from-server"], membership_id=membership["id"]
    )
    artifact._aliases = ["known"]
    artifact._saved_aliases = ["known"]

    artifact.description = "updated description"
    artifact.save()

    assert "$includeAliases" not in update_response.requests[0].query
    assert artifact.version == "v0"
    assert artifact.aliases == ["known"]
    assert aliases_response.total_calls == 0


@pytest.mark.parametrize("pagination_enabled", [True, False])
def test_linked_save_keeps_portfolio_version_and_aliases(
    logged_artifact: Artifact,
    linked_artifact: Artifact,
    wandb_backend_spy: WandbBackendSpy,
    pagination_enabled: bool,
):
    linked = linked_artifact
    linked_at = linked.linked_at
    # UpdateArtifact describes the source artifact, not the link.
    update_response = _stub_update(
        wandb_backend_spy,
        logged_artifact,
        _source_membership_dict(logged_artifact, version_index=0),
    )
    aliases_response = _stub_alias_page(
        wandb_backend_spy,
        ["v7", "portfolio-only"],
        membership_id=PORTFOLIO_MEMBERSHIP_ID,
    )

    linked.description = "updated source description"
    linked.save()

    sent_query = update_response.requests[0].query
    assert "$includeAliases" not in sent_query
    assert "artifactMembership" not in sent_query
    assert linked.is_link is True
    assert linked.version == "v7"
    assert linked.linked_at == linked_at
    assert aliases_response.total_calls == 0
    assert linked.aliases == ["portfolio-only"]
    alias_vars = aliases_response.requests[0].variables
    assert alias_vars["project"] == PORTFOLIO_PROJECT
    assert alias_vars["name"] == f"{PORTFOLIO_COLLECTION}:v7"


@pytest.mark.parametrize("pagination_enabled", [True, False])
def test_linked_alias_edit_targets_portfolio(
    logged_artifact: Artifact,
    linked_artifact: Artifact,
    wandb_backend_spy: WandbBackendSpy,
    pagination_enabled: bool,
):
    linked = linked_artifact
    _stub_update(
        wandb_backend_spy,
        logged_artifact,
        _source_membership_dict(logged_artifact, version_index=0),
    )
    _stub_alias_page(
        wandb_backend_spy,
        ["v7", "portfolio-only"],
        membership_id=PORTFOLIO_MEMBERSHIP_ID,
    )
    membership = _membership_dict(
        logged_artifact,
        project=PORTFOLIO_PROJECT,
        collection=PORTFOLIO_COLLECTION,
        version_index=7,
    )
    target_response = _stub(
        wandb_backend_spy,
        "ArtifactAliasTarget",
        {
            "project": {
                "artifactCollection": {
                    **membership["artifactCollection"],
                    "artifactMembership": membership,
                }
            }
        },
    )
    success = {"result": {"success": True}}
    add_response = _stub(wandb_backend_spy, "AddAliases", success)
    delete_response = _stub(wandb_backend_spy, "DeleteAliases", success)

    linked.aliases = ["prod"]
    linked.save()

    assert linked.version == "v7"
    assert linked.aliases == ["prod"]
    assert linked._saved_aliases == ["prod"]
    assert target_response.total_calls == 2
    for request in target_response.requests:
        assert request.variables == {
            "entity": logged_artifact.entity,
            "project": PORTFOLIO_PROJECT,
            "collection": PORTFOLIO_COLLECTION,
            "version": "v7",
        }
    assert add_response.total_calls == 1
    assert delete_response.total_calls == 1
    for response, alias_name in (
        (add_response, "prod"),
        (delete_response, "portfolio-only"),
    ):
        alias = response.requests[0].variables["input"]["aliases"][0]
        assert alias["entityName"] == logged_artifact.entity
        assert alias["projectName"] == PORTFOLIO_PROJECT
        assert alias["artifactCollectionName"] == PORTFOLIO_COLLECTION
        assert alias["alias"] == alias_name
