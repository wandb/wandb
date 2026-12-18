"""WB artifact storage handler."""

from __future__ import annotations

import os
from typing import TYPE_CHECKING, Literal
from urllib.parse import urlparse

from wandb.sdk.artifacts.artifact_file_cache import get_artifact_file_cache
from wandb.sdk.artifacts.artifact_manifest_entry import ArtifactManifestEntry
from wandb.sdk.artifacts.storage_handler import StorageHandler
from wandb.sdk.lib.hashutil import hex_to_b64_id
from wandb.sdk.lib.paths import FilePathStr, StrPath, URIStr

if TYPE_CHECKING:
    from urllib.parse import ParseResult

    from wandb.apis.public import Api
    from wandb.sdk.artifacts.artifact import Artifact
    from wandb.sdk.artifacts.artifact_file_cache import ArtifactFileCache


def _validate_entry_ref(ref: str) -> None:
    # ref_url() embeds the filename verbatim. URL parsing on download would
    # split or strip these characters and could select a different file.
    if any(char in ref for char in "?#\r\n\t"):
        raise ValueError(
            "Cannot save an ambiguous artifact reference. Rename the source file "
            "to remove '?', '#', tabs, or line breaks."
        )


class WBArtifactHandler(StorageHandler):
    """Handles loading and storing Artifact reference-type files."""

    _scheme: Literal["wandb-artifact"]
    _cache: ArtifactFileCache
    _client: Api | None

    def __init__(self) -> None:
        self._scheme = "wandb-artifact"
        self._cache = get_artifact_file_cache()
        self._client = None

    def can_handle(self, parsed_url: ParseResult) -> bool:
        return parsed_url.scheme == self._scheme

    @property
    def client(self) -> Api:
        from wandb.apis.public import Api

        if self._client is None:
            self._client = Api()
        return self._client

    def load_path(
        self,
        manifest_entry: ArtifactManifestEntry,
        local: bool = False,
        dest_path: str | None = None,
    ) -> URIStr | FilePathStr:
        """Load the file in the specified artifact given its corresponding entry.

        Download the referenced artifact; create and return a new symlink to the caller.

        Args:
            manifest_entry (ArtifactManifestEntry): The index entry to load

        Returns:
            (os.PathLike): A path to the file represented by `index_entry`
        """
        # We don't check for cache hits here. Since we have 0 for size (since this
        # is a cross-artifact reference which and we've made the choice to store 0
        # in the size field), we can't confirm if the file is complete. So we just
        # rely on the dep_artifact entry's download() method to do its own cache
        # check.

        # Parse the reference path and download the artifact if needed
        parsed = urlparse(manifest_entry.ref)
        artifact_id = hex_to_b64_id(parsed.netloc)
        artifact_file_path = str(parsed.path).removeprefix("/")

        dep_artifact = self.client._artifact_from_id(artifact_id)
        assert dep_artifact is not None
        dep_entry = dep_artifact.get_entry(artifact_file_path)
        if not local:
            return dep_entry.ref_target()
        if dest_path is None:
            return dep_entry.download()

        # Skipping the cache: load the dependency's file straight to `dest_path`.
        policy = dep_artifact.manifest.storage_policy
        if dep_entry.ref is not None:
            return policy.load_reference(dep_entry, local=True, dest_path=dest_path)
        return policy.load_file(dep_artifact, dep_entry, dest_path=dest_path)

    def store_path(
        self,
        artifact: Artifact,
        path: URIStr | FilePathStr,
        name: StrPath | None = None,
        checksum: bool = True,
        max_objects: int | None = None,
    ) -> list[ArtifactManifestEntry]:
        """Store the file or directory at the given path into the specified artifact.

        Recursively resolves the reference until the result is a concrete asset.

        Args:
            artifact: The artifact doing the storing path (str): The path to store name
            (str): If specified, the logical name that should map to `path`

        Returns:
            (list[ArtifactManifestEntry]): A list of manifest entries to store within
            the artifact
        """
        parsed = urlparse(path)
        target = self.client._artifact_from_id(hex_to_b64_id(parsed.netloc))
        if target is None:
            raise ValueError("Referenced artifact is unavailable")
        return [self.store_entry(target.get_entry(parsed.path.removeprefix("/")), name)]

    @staticmethod
    def store_entry(
        entry: ArtifactManifestEntry, name: StrPath | None = None
    ) -> ArtifactManifestEntry:
        """Flatten nested references using the source client's permissions."""
        seen: set[str] = set()
        while (artifact_id := entry._referenced_artifact_id()) is not None:
            assert entry.ref is not None
            _validate_entry_ref(entry.ref)
            if entry.ref in seen:
                raise ValueError("Cyclic artifact reference")
            seen.add(entry.ref)
            target = entry.parent_artifact()._referenced_artifact_from_id(artifact_id)
            if target is None:
                raise ValueError("Referenced artifact is unavailable")
            entry = target.get_entry(urlparse(entry.ref).path.removeprefix("/"))

        ref = entry.ref_url()
        _validate_entry_ref(ref)
        return ArtifactManifestEntry(
            path=name or os.path.basename(entry.path),
            ref=ref,
            size=0,
            digest=entry.digest,
        )
