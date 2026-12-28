from unittest.mock import Mock

import pytest
from wandb.proto import wandb_internal_pb2 as pb
from wandb.sdk.artifacts._gqlutils import link_artifact_gql_options, record_artifact_use


@pytest.mark.parametrize("server_takes_artifact_location", [True, False])
@pytest.mark.parametrize("use_as", ["test-use-as", None])
def test_record_artifact_use_query(server_takes_artifact_location, use_as):
    service_api = Mock()
    service_api.feature_enabled.return_value = server_takes_artifact_location
    service_api.execute_graphql.return_value = {
        "useArtifact": {"artifact": {"id": "test-artifact-id"}}
    }

    result = record_artifact_use(
        service_api,
        artifact_id="test-artifact-id",
        entity_name="test-entity",
        project_name="test-project",
        run_name="test-run",
        artifact_entity_name="test-artifact-entity",
        artifact_project_name="test-artifact-project",
        use_as=use_as,
    )

    assert result == {"id": "test-artifact-id"}
    query, variables = service_api.execute_graphql.call_args.args
    assert variables["entityName"] == "test-entity"
    assert variables["runName"] == "test-run"
    assert ("usedAs: $usedAs" in query) == (use_as is not None)
    assert ("artifactEntityName" in query) == server_takes_artifact_location
    assert ("artifactEntityName" in variables) == server_takes_artifact_location


@pytest.mark.parametrize(
    (
        "membership_enabled",
        "pagination_enabled",
        "omitted_fields",
        "omitted_variables",
        "include_aliases",
    ),
    [
        (False, True, {"artifactMembership"}, {"includeAliases"}, None),
        (True, False, set(), set(), False),
        (True, True, {"aliases"}, {"includeAliases"}, None),
    ],
)
def test_link_artifact_gql_options(
    membership_enabled,
    pagination_enabled,
    omitted_fields,
    omitted_variables,
    include_aliases,
):
    enabled = {
        pb.ARTIFACT_MEMBERSHIP_IN_LINK_ARTIFACT_RESPONSE: membership_enabled,
        pb.ARTIFACT_MEMBERSHIP_ALIASES_PAGINATION: pagination_enabled,
        pb.ARTIFACT_DIGEST_ALGORITHM: True,
    }
    service_api = Mock()
    service_api.feature_enabled.side_effect = lambda feature, **_: enabled[feature]
    gql_vars = {}

    omit_fields, omit_variables = link_artifact_gql_options(service_api, gql_vars)

    assert omit_fields == omitted_fields
    assert omit_variables == omitted_variables
    assert gql_vars.get("includeAliases") == include_aliases
