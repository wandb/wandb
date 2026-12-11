"""Save new artifact versions without a run through the wandb-core API."""

from __future__ import annotations

from typing import TYPE_CHECKING

if TYPE_CHECKING:
    from wandb.apis.public.service_api import ServiceApi

    from .artifact import Artifact


def save_without_run(
    service_api: ServiceApi,
    artifact: Artifact,
    *,
    entity: str,
    project: str,
) -> str:
    """Upload and commit the artifact without a run, then return its ID."""
    from wandb.proto.wandb_api_pb2 import ApiRequest, SaveArtifactRequest
    from wandb.sdk.artifacts.staging import get_staging_dir
    from wandb.sdk.interface.interface import InterfaceBase

    record = InterfaceBase._make_artifact(artifact)
    record.entity = entity
    record.project = project
    record.user_created = True
    record.finalize = True
    record.aliases.append("latest")

    request = ApiRequest(
        save_artifact_request=SaveArtifactRequest(
            artifact=record,
            staging_dir=get_staging_dir(),
        )
    )
    response = service_api.send_api_request(request, timeout=None)
    return response.save_artifact_response.artifact_id
