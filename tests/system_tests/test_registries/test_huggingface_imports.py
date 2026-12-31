from __future__ import annotations

from pytest import mark, raises
from wandb import CommError

from tests.fixtures.huggingface import import_fragment_dict


@mark.parametrize(
    "explicit,configured,expected",
    [
        ("chosen", "configured", "chosen"),
        (None, "configured", "configured"),
        (None, None, "team-org"),
    ],
)
def test_check_source_organization(
    wandb_backend_spy, api, explicit, configured, expected
):
    gql = wandb_backend_spy.gql
    api.settings.update(organization=configured, entity="default-team")
    lookup = gql.Constant(
        content={
            "data": {
                "entity": {
                    "name": "other-team",
                    "organization": {
                        "name": "team-org",
                        "orgEntity": {"name": "team-org-entity"},
                    },
                    "user": None,
                }
            }
        }
    )
    wandb_backend_spy.stub_gql(
        gql.Matcher(
            operation="FetchOrgInfoFromEntity", variables={"entity": "other-team"}
        ),
        lookup,
    )
    wandb_backend_spy.stub_gql(
        gql.Matcher(
            operation="RegistryHuggingFaceSource",
            variables={
                "organization": expected,
                "hfRepoId": "org/model",
                "hfRevision": "main",
                "entityName": "other-team",
                "hfTokenSecretName": "hf-token",
            },
        ),
        gql.Constant(
            content={
                "data": {
                    "organization": {
                        "registryHuggingFaceSource": {
                            "status": "OK",
                            "message": "ready",
                            "resolvedRevision": "abc123",
                            "sizeBytes": 42,
                            "files": [{"path": "weights", "sizeBytes": 42}],
                        }
                    }
                }
            }
        ),
    )

    source = api.check_huggingface_source(
        "org/model",
        revision="main",
        organization=explicit,
        entity="other-team",
        token_secret_name="hf-token",
    )

    assert lookup.total_calls == int(expected == "team-org")
    assert source.status == "OK"
    assert source.resolved_revision == "abc123"
    assert source.size_bytes == 42
    assert source.files[0].path == "weights"


@mark.parametrize("status", ["UNKNOWN", "NOT_FOUND"])
def test_source_status(wandb_backend_spy, api, status):
    gql = wandb_backend_spy.gql
    wandb_backend_spy.stub_gql(
        gql.Matcher(
            operation="RegistryHuggingFaceSource",
            variables={"organization": "acme", "hfRepoId": "org/model"},
        ),
        gql.Constant(
            content={
                "data": {
                    "organization": {
                        "registryHuggingFaceSource": {
                            "status": status,
                            "message": None,
                            "resolvedRevision": None,
                            "sizeBytes": None,
                            "files": [],
                        }
                    }
                }
            }
        ),
    )
    assert (
        api.check_huggingface_source("org/model", organization="acme").status == status
    )


@mark.parametrize(
    "operation", ["RegistryHuggingFaceSource", "RegistryHuggingFaceImports"]
)
@mark.parametrize("debug", ["true", "false"])
def test_missing_organization(wandb_backend_spy, api, operation, debug, monkeypatch):
    monkeypatch.setenv("WANDB_DEBUG", debug)
    gql = wandb_backend_spy.gql
    wandb_backend_spy.stub_gql(
        gql.Matcher(operation=operation, variables={"organization": "missing-org"}),
        gql.Constant(content={"data": {"organization": None}}),
    )
    with raises(CommError, match="missing-org"):
        if operation == "RegistryHuggingFaceSource":
            api.check_huggingface_source("org/model", organization="missing-org")
        else:
            next(api.huggingface_imports("missing-org"))


def test_page_error(wandb_backend_spy, api):
    gql = wandb_backend_spy.gql
    wandb_backend_spy.stub_gql(
        gql.Matcher(
            operation="RegistryHuggingFaceImports",
            variables={"organization": "acme", "cursor": "resume"},
        ),
        gql.Constant(content={"errors": [{"message": "invalid cursor"}]}),
    )
    imports = api.huggingface_imports("acme", start="resume")
    with raises(CommError, match="invalid cursor"):
        next(imports)


def test_import_pages_and_failure_details(wandb_backend_spy, api):
    gql = wandb_backend_spy.gql
    first = import_fragment_dict(id="aW1wb3J0OjE=")
    failed = import_fragment_dict(
        id="aW1wb3J0OjI=",
        state="FAILED",
        errorCode="HF_TOKEN_INVALID",
        errorMessage="bad token",
    )
    pages = []
    for cursor, end, item in [(None, "c1", first), ("c1", None, failed)]:
        row = {
            k: v
            for k, v in item.items()
            if k not in ("events", "errorCode", "errorMessage")
        }
        page = gql.Constant(
            content={
                "data": {
                    "organization": {
                        "registryHuggingFaceImports": {
                            "pageInfo": {
                                "hasNextPage": end is not None,
                                "endCursor": end,
                            },
                            "edges": [{"node": row}],
                        }
                    }
                }
            }
        )
        pages.append(page)
        wandb_backend_spy.stub_gql(
            gql.Matcher(
                operation="RegistryHuggingFaceImports",
                variables={
                    "organization": "acme",
                    "cursor": cursor,
                    "perPage": 1,
                    "states": ["RUNNING", "FAILED"],
                    "includeDeleted": True,
                },
            ),
            page,
        )
    details = gql.Constant(content={"data": {"registryHuggingFaceImport": failed}})
    wandb_backend_spy.stub_gql(
        gql.Matcher(
            operation="RegistryHuggingFaceImport", variables={"id": failed["id"]}
        ),
        details,
    )

    imports = list(
        api.huggingface_imports(
            "acme", states=["RUNNING", "FAILED"], include_deleted=True, per_page=1
        )
    )
    assert [imp.id for imp in imports] == [first["id"], failed["id"]]
    assert all(imp.events == [] for imp in imports)
    for page in pages:
        assert page.total_calls == 1
        assert "errorCode" not in page.requests[0].query
        assert "errorMessage" not in page.requests[0].query
    assert details.total_calls == 0
    assert imports[1].error_code == "HF_TOKEN_INVALID"
    assert imports[1].error_message == "bad token"
    assert details.total_calls == 1
