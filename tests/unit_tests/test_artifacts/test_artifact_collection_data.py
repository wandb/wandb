from __future__ import annotations

from typing import Any
from unittest.mock import Mock

from pydantic import ValidationError
from pytest import fixture, mark, param, raises
from wandb.apis.public.artifacts import ArtifactCollection
from wandb.sdk.artifacts._models import ArtifactCollectionData


def make_collection_data(**overrides: Any) -> ArtifactCollectionData:
    kwargs: dict[str, Any] = dict(
        __typename="ArtifactPortfolio",
        id="collection-id",
        name="orig",
        type="model",
        description="orig description",
        created_at="2026-01-01T00:00:00",
        project="project",
        project_id="project-id",
        entity="entity",
    )
    return ArtifactCollectionData(**{**kwargs, **overrides})


@fixture
def collection_data() -> ArtifactCollectionData:
    return make_collection_data()


@fixture
def collection() -> ArtifactCollection:
    """A public `ArtifactCollection` backed by a mocked service API."""
    # Bypassing `__init__` to avoid fetching the collection from the server.
    obj = object.__new__(ArtifactCollection)
    obj._service_api = Mock()
    obj._saved = make_collection_data()
    obj._current = obj._saved.model_copy(deep=True)
    return obj


def sent_mutation_inputs(collection: ArtifactCollection) -> list[dict[str, Any]]:
    """The `input` variables of every GraphQL mutation the collection sent."""
    mock_execute = collection._service_api.execute_graphql
    return [call.kwargs["variables"]["input"] for call in mock_execute.call_args_list]


# Collection name validation behavior
@mark.parametrize(
    "name",
    [
        param("renamed", id="simple"),
        param("with-dashes_and_underscores.and.dots", id="punctuation"),
        param("with spaces", id="internal-space"),
        param("n" * 128, id="max-length"),
    ],
)
def test_collection_name_valid(collection_data: ArtifactCollectionData, name: str):
    collection_data.name = name
    assert collection_data.name == name


@mark.parametrize(
    "name",
    [
        param("", id="empty"),
        param(" ", id="single-space"),
        param(" " * 16, id="many-spaces"),
        param("\t", id="tab"),
        param("\n", id="newline"),
        param("\u00a0", id="non-breaking-space"),
        param(b"", id="empty-bytes"),
        param(b"   ", id="whitespace-bytes"),
    ],
)
def test_collection_name_rejects_empty_or_whitespace_on_assignment(
    collection_data: ArtifactCollectionData, name: str | bytes
):
    with raises(ValidationError):
        collection_data.name = name  # type: ignore[assignment]

    # The rejected assignment must leave the prior name untouched
    assert collection_data.name == "orig"


@mark.parametrize("name", ["", " ", "\t"])
def test_collection_name_rejects_empty_or_whitespace_on_init(name: str):
    with raises(ValidationError):
        make_collection_data(name=name)


@mark.parametrize(
    ("name", "message"),
    [
        param("a/b", "must not contain any of the following characters", id="slash"),
        param(b"a/b", "must not contain any of the following characters", id="bytes"),
        param("n" * 129, "longer than 128 characters", id="too-long"),
        param(" ", "cannot be empty or whitespace", id="whitespace"),
    ],
)
def test_collection_name_error_messages(
    collection_data: ArtifactCollectionData, name: str | bytes, message: str
):
    with raises(ValidationError, match=message):
        collection_data.name = name  # type: ignore[assignment]


@mark.parametrize(
    "name",
    [
        param(None, id="none"),
        param(123, id="int"),
        param(1.5, id="float"),
        param(True, id="bool"),
        param([], id="empty-list"),
        param(["a"], id="list"),
        param({}, id="dict"),
        param(("a",), id="tuple"),
    ],
)
def test_collection_name_rejects_non_strings_with_validation_error(
    collection_data: ArtifactCollectionData, name: Any
):
    """Non-string names should fail pydantic validation, not raise e.g. `AttributeError`."""
    with raises(ValidationError, match="valid string"):
        collection_data.name = name

    assert collection_data.name == "orig"


# ArtifactCollection save() and rename behavior
def test_rejected_rename_sends_no_mutation_and_preserves_name(
    collection: ArtifactCollection,
):
    with raises(ValidationError):
        collection.name = ""

    assert collection.name == "orig"
    assert collection._saved.name == "orig"
    assert sent_mutation_inputs(collection) == []


def test_save_after_rejected_rename_keeps_original_name(
    collection: ArtifactCollection,
):
    with raises(ValidationError):
        collection.name = "   "

    collection.save()

    (mutation_input,) = sent_mutation_inputs(collection)
    assert mutation_input["name"] == "orig"


def test_valid_rename_is_saved(collection: ArtifactCollection):
    collection.name = "renamed"
    collection.save()

    (mutation_input,) = sent_mutation_inputs(collection)
    assert mutation_input["name"] == "renamed"
    assert collection._saved.name == "renamed"

