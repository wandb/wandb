"""Supported fields for artifact automation filter tests."""

from wandb._filters import FilterableField
from wandb.automations import ArtifactEvent, EventType

# The server supports this field but ArtifactEvent doesn't expose it.
COLLECTION_NAME = FilterableField(server_name="collection_name")

MUTATION_FILTER_FIELDS = {
    EventType.ADD_ARTIFACT_ALIAS: ArtifactEvent.alias,
    EventType.ADD_ARTIFACT_TAG: ArtifactEvent.tag,
    EventType.ADD_COLLECTION_TAG: ArtifactEvent.tag,
    EventType.LINK_ARTIFACT: COLLECTION_NAME,
    EventType.REMOVE_ARTIFACT_TAG: ArtifactEvent.tag,
    EventType.REMOVE_COLLECTION_TAG: ArtifactEvent.tag,
    EventType.CREATE_ARTIFACT: COLLECTION_NAME,
    EventType.UNLINK_ARTIFACT: COLLECTION_NAME,
}
