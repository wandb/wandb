"""Prepare W&B media values for CES-backed EvalTable writes.

This module stores supported media durably and returns its W&B media JSON, with
an artifact or run-file reference, which wandb-core converts into a CES extension
value. Supported implementations preserve these source semantics:

* Newly created media is bound to the active run and stored as a run file.
* Media already bound to the active run reuses its run file. Media bound to a
  different run is copied before binding, leaving the original object unchanged.
* Artifact-backed media preserves its committed W&B artifact URI. External
  reference artifacts are unsupported because CES cannot authenticate to them.
"""

from __future__ import annotations

import copy
import json
import os
import pathlib
import shutil
from dataclasses import dataclass
from typing import TYPE_CHECKING, Any, Literal, TypeVar

from wandb import util
from wandb.errors import UsageError
from wandb.sdk.data_types.audio import Audio
from wandb.sdk.data_types.base_types.media import Media
from wandb.sdk.data_types.bokeh import Bokeh
from wandb.sdk.data_types.helper_types.bounding_boxes_2d import BoundingBoxes2D
from wandb.sdk.data_types.helper_types.image_mask import ImageMask
from wandb.sdk.data_types.html import Html
from wandb.sdk.data_types.image import Image
from wandb.sdk.data_types.molecule import Molecule
from wandb.sdk.data_types.object_3d import Object3D
from wandb.sdk.data_types.video import Video
from wandb.sdk.lib import filesystem
from wandb.sdk.lib.paths import LogicalPath

if TYPE_CHECKING:
    from wandb.sdk.data_types.helper_types.classes import Classes
    from wandb.sdk.wandb_run import Run


MediaType = Literal[
    "image-file",
    "audio-file",
    "video-file",
    "html-file",
    "bokeh-file",
    "object3D-file",
    "molecule-file",
    "image-list",
]
_MediaFieldSource = Literal["inputs", "outputs"]
_DIGEST_PATH_LENGTH = 30
_MediaT = TypeVar("_MediaT", bound=Media)

IMAGE_LIST_TYPE: Literal["image-list"] = "image-list"


@dataclass(frozen=True)
class PreparedMediaCell:
    """Encoded W&B media JSON for one media cell.

    `media_json` is the compact JSON sent to wandb-core (which rejects the table
    if the cell's CES extension value is 3.5 MB or more of compact JSON,
    ClickHouse's single-row insert limit).

    `run_files` lists the run files that the media references, relative to the
    run's files directory, whether or not this call placed them there. The caller
    must have wandb-core upload them.
    """

    media_json: str
    media_type: MediaType
    run_files: tuple[str, ...]


@dataclass(frozen=True)
class EvalTableMediaField:
    """Identify media so overlay labels use the same config keys as run media."""

    eval_table_key: str
    source: _MediaFieldSource
    column_name: str

    def singleton_key(self, overlay_key: str) -> str:
        media_key = f"{self.eval_table_key}/{self.source}/{self.column_name}"
        return f"{media_key}_wandb_delimeter_{overlay_key}"


def _add_missing_class_labels(
    labels: dict[int | str, str],
    new_labels: dict[int | str, str],
) -> None:
    """Adds entries from new_labels whose class IDs are missing from labels.

    IDs are compared as strings because resumed runs load config through JSON,
    which turns integer class IDs into string keys.
    """
    known_ids = {str(class_id) for class_id in labels}
    for class_id, name in new_labels.items():
        if str(class_id) not in known_ids:
            labels[class_id] = name
            known_ids.add(str(class_id))


class ClassLabelAccumulator:
    def __init__(self) -> None:
        self._labels: dict[
            tuple[str, str],
            dict[int | str, str],
        ] = {}

    def add(
        self,
        media: Media,
        field: EvalTableMediaField,
        overlay_key: str,
        class_labels: dict[int | str, str] | None,
    ) -> None:
        if class_labels is None:
            return

        if isinstance(media, BoundingBoxes2D):
            singleton_type = "bounding_box/class_labels"
        elif isinstance(media, ImageMask):
            singleton_type = "mask/class_labels"
        else:
            return

        key = (singleton_type, field.singleton_key(overlay_key))
        _add_missing_class_labels(self._labels.setdefault(key, {}), class_labels)

    def flush(self, run: Run) -> None:
        for (singleton_type, singleton_key), class_labels in self._labels.items():
            existing_entry = (
                run._config["_wandb"].get(singleton_type, {}).get(singleton_key)
            )
            existing_labels = (
                existing_entry.get("value")
                if isinstance(existing_entry, dict)
                else None
            )
            merged_labels = (
                dict(existing_labels) if isinstance(existing_labels, dict) else {}
            )
            # Preserve established names on ID collisions, matching Table schemas.
            _add_missing_class_labels(merged_labels, class_labels)
            run._add_singleton(singleton_type, singleton_key, merged_labels)


class UnsupportedMediaVariantError(TypeError):
    """Raised when EvalTable supports a media type but not its backing data."""

    def __init__(self, message: str, *, stub_warning: str) -> None:
        super().__init__(message)
        self.stub_warning = stub_warning


# Supported file media classes and the `_type` of their W&B media JSON.
_FILE_MEDIA_TYPES: tuple[tuple[type[Media], MediaType], ...] = (
    (Image, "image-file"),
    (Audio, "audio-file"),
    (Video, "video-file"),
    (Html, "html-file"),
    (Bokeh, "bokeh-file"),
    (Object3D, "object3D-file"),
    (Molecule, "molecule-file"),
)
_MEDIA_CELL_TYPES = ((list, IMAGE_LIST_TYPE), *_FILE_MEDIA_TYPES)
SUPPORTED_WANDB_MEDIA_TYPES: tuple[type[Media], ...] = tuple(
    media_class for media_class, _ in _FILE_MEDIA_TYPES
)


def is_supported_wandb_media(value: Any) -> bool:
    return isinstance(value, SUPPORTED_WANDB_MEDIA_TYPES)


def media_type(media: Media | list[Image]) -> MediaType:
    """Return the `_type` of the media's W&B media JSON."""
    for media_class, wandb_media_type in _MEDIA_CELL_TYPES:
        if isinstance(media, media_class):
            return wandb_media_type
    raise UsageError(
        f"CES EvalTable does not support media type {type(media).__name__!r}."
    )


def prepare_media(
    media: Media | list[Image],
    run: Run,
    field: EvalTableMediaField,
    class_label_accumulator: ClassLabelAccumulator | None = None,
) -> PreparedMediaCell:
    """Prepare supported media for one EvalTable cell in the active run."""
    if isinstance(media, list):
        return _prepare_image_list(media, run, field, class_label_accumulator)

    run_files: list[str] = []
    wandb_media_type = media_type(media)
    cell = _prepare_media_file(media, run, field, class_label_accumulator, run_files)
    return _prepared_media_cell(
        cell,
        media_type=wandb_media_type,
        run_files=tuple(run_files),
    )


def _prepare_image_list(
    images: list[Image],
    run: Run,
    field: EvalTableMediaField,
    class_label_accumulator: ClassLabelAccumulator | None,
) -> PreparedMediaCell:
    # An unsupported reference drops the entire cell and its overlay labels.
    for image in images:
        if _committed_artifact_ref_url(image) is None and image._run is not run:
            _validate_run_file(image)
        for _, overlay in _image_overlays(image):
            if overlay._run is not run:
                _validate_run_file(overlay)

    run_files: list[str] = []
    items = [
        _prepare_media_file(image, run, field, class_label_accumulator, run_files)
        for image in images
    ]
    return _prepared_media_cell(
        {"_type": IMAGE_LIST_TYPE, "items": items},
        media_type=IMAGE_LIST_TYPE,
        run_files=tuple(run_files),
    )


def _prepare_media_file(
    media: Media,
    run: Run,
    field: EvalTableMediaField,
    class_label_accumulator: ClassLabelAccumulator | None,
    run_files: list[str],
) -> dict[str, Any]:
    if (path := media._path) is not None:
        _check_renderable_format(media, path)
    working_media = (
        _image_for_run(media, run)
        if isinstance(media, Image)
        else _media_for_run(media, run)
    )
    if _committed_artifact_ref_url(working_media) is None:
        run_files.append(
            _ensure_eval_table_run_file(working_media, run, field.eval_table_key)
        )
    if isinstance(working_media, Image):
        run_files.extend(
            _prepare_image_overlays(working_media, run, field, class_label_accumulator)
        )

    return working_media.to_json(run)


def _check_renderable_format(media: Media, path: str) -> None:
    """Reject formats the CES table cannot render before staging their files."""
    if isinstance(media, Object3D) and not path.endswith(".pts.json"):
        supported = "point clouds (.pts.json)"
    elif isinstance(media, Molecule) and not path.endswith((".pdb", ".cif")):
        supported = "PDB and CIF files"
    else:
        return

    message = f"EvalTable supports only {supported} for wandb.{type(media).__name__}."
    raise UnsupportedMediaVariantError(
        f"{message} Pass unsupported_media_mode='stub' to log null instead.",
        stub_warning=f"{message} This value will be logged as null.",
    )


def _prepare_image_overlays(
    image: Image,
    run: Run,
    field: EvalTableMediaField,
    class_label_accumulator: ClassLabelAccumulator | None,
) -> list[LogicalPath]:
    """Place the image's overlay files in the run and return their run files."""
    run_files: list[LogicalPath] = []
    accumulated_labels = class_label_accumulator or ClassLabelAccumulator()
    for overlay_key, overlay in _image_overlays(image):
        run_files.append(
            _ensure_eval_table_run_file(overlay, run, field.eval_table_key)
        )
        accumulated_labels.add(
            overlay,
            field,
            overlay_key,
            _overlay_class_labels(overlay, image._classes),
        )

    if class_label_accumulator is None:
        accumulated_labels.flush(run)
    return run_files


def _prepared_media_cell(
    media_json: dict[str, Any],
    *,
    media_type: MediaType,
    run_files: tuple[str, ...],
) -> PreparedMediaCell:
    encoded = json.dumps(
        media_json,
        allow_nan=False,
        ensure_ascii=False,
        separators=(",", ":"),
    )
    return PreparedMediaCell(
        media_json=encoded,
        media_type=media_type,
        run_files=run_files,
    )


def _media_for_run(media: _MediaT, run: Run) -> _MediaT:
    if media._run is run:
        return media
    return _unbound_copy(media)


def _image_for_run(image: Image, run: Run) -> Image:
    cloned = _media_for_run(image, run)
    if cloned is image:
        cloned = copy.copy(image)
    cloned._boxes = (
        {key: _media_for_run(box, run) for key, box in image._boxes.items()}
        if image._boxes
        else None
    )
    cloned._masks = (
        {key: _media_for_run(mask, run) for key, mask in image._masks.items()}
        if image._masks
        else None
    )
    return cloned


def _unbound_copy(media: _MediaT) -> _MediaT:
    cloned = copy.copy(media)
    cloned._run = None
    # The original retains ownership of temporary files, so preparation copies them.
    cloned._is_tmp = False
    return cloned


# Keyed by the Image's overlay dict key, which `Image.to_json` emits and the
# frontend joins labels on. Path-backed masks never set their own `_key`.
def _image_overlays(image: Image) -> list[tuple[str, Media]]:
    overlays: list[tuple[str, Media]] = []
    if image._boxes:
        overlays.extend(image._boxes.items())
    if image._masks:
        overlays.extend(image._masks.items())
    return overlays


def _committed_artifact_ref_url(media: Media) -> str | None:
    ref_url = media._get_artifact_entry_ref_url()
    if util._is_artifact_string(ref_url):
        _check_external_reference_artifact(media)
        return ref_url
    return None


def _check_external_reference_artifact(media: Media) -> None:
    source = media._artifact_source
    if source is None:
        return

    # A W&B artifact URI can wrap external storage that the EvalTable service
    # cannot access.
    artifact = source.artifact
    entry_names = []
    if source.name is not None:
        entry_names.append(media.with_suffix(source.name))
    if media._path is not None:
        media_entry_name = artifact._local_path_to_name(media._path)
        if media_entry_name is not None:
            entry_names.append(media_entry_name)

    for entry_name in entry_names:
        entry = artifact.get_entry(entry_name)
        is_external_reference = (
            entry.ref is not None and not entry._is_artifact_reference()
        )
        if is_external_reference:
            type_name = type(media).__name__
            raise UnsupportedMediaVariantError(
                f"EvalTable does not support wandb.{type_name} values backed by "
                "external reference artifacts. Pass unsupported_media_mode='stub' "
                "to log null instead.",
                stub_warning=(
                    f"wandb.{type_name} values backed by external reference artifacts "
                    "are not supported by EvalTable. They will be logged as null."
                ),
            )


# Only unbound media may enter the EvalTable run-file namespace. Callers preserve
# committed artifact references and copy cross-run media before binding.
def _ensure_eval_table_run_file(
    media: Media,
    run: Run,
    eval_table_key: str,
) -> LogicalPath:
    """Bind media to a run file and return its path in the run's files directory.

    Args:
        media: The media to bind.
        run: The run whose files directory receives the media's file.
        eval_table_key: The history key the EvalTable is logged at.
    """
    if media._run is run:
        return _logical_run_file_path(media, run)

    if media._run is not None:
        raise UsageError(
            f"Cannot rebind {type(media).__name__} from a different run in place."
        )

    _validate_run_file(media)

    assert media._path is not None
    assert media._sha256 is not None
    extension = media._extension
    if extension is None:
        _, extension = os.path.splitext(os.path.basename(media._path))

    relative_subdir = os.path.relpath(media.get_media_subdir(), "media")
    safe_eval_table_key = util.make_file_path_upload_safe(str(eval_table_key))
    directory = os.path.join(
        "media", "eval_tables", relative_subdir, safe_eval_table_key
    )
    # A 120-bit prefix has about a 1 in 2.7 quintillion collision chance among
    # one billion files.
    logical_path = os.path.join(
        directory,
        f"{media._sha256[:_DIGEST_PATH_LENGTH]}{extension}",
    )
    _place_media_file_in_run(media, run, logical_path)
    return LogicalPath(logical_path)


def _validate_run_file(media: Media) -> None:
    _check_external_reference_artifact(media)

    if media.path_is_reference(media._path):
        type_name = type(media).__name__
        raise UnsupportedMediaVariantError(
            f"EvalTable does not support wandb.{type_name} values that reference "
            "external storage. Pass unsupported_media_mode='stub' to log null instead.",
            stub_warning=(
                f"wandb.{type_name} values that reference external storage are not "
                "supported by EvalTable. They will be logged as null."
            ),
        )

    if not media.file_is_set():
        raise UsageError(
            f"Cannot log {type(media).__name__} in an EvalTable without a file."
        )


# Mirrors the file placement in `Media.bind_to_run`, which only supports its own
# key/step/id naming, so EvalTables can keep content-addressed paths for dedupe.
def _place_media_file_in_run(media: Media, run: Run, logical_path: str) -> None:
    """Move, link, or copy the media's file to a path in the run's files directory."""
    assert media._path is not None
    new_path = os.path.join(run.dir, logical_path)
    # Media repeated across rows shares one content-addressed file, so copy it
    # once.
    if not media._is_tmp and os.path.exists(new_path):
        media._path = new_path
        media._run = run
        return

    filesystem.mkdir_exists_ok(os.path.dirname(new_path))

    if media._is_tmp:
        shutil.move(media._path, new_path)
        media._is_tmp = False
    elif run._settings.allow_media_symlink:
        filesystem.link_or_copy(
            run._settings,
            pathlib.Path(media._path).resolve(),
            pathlib.Path(new_path),
        )
    else:
        shutil.copy(media._path, new_path)

    media._path = new_path
    media._run = run


def _logical_run_file_path(media: Media, run: Run) -> LogicalPath:
    if media._path is None:
        raise UsageError(f"Bound {type(media).__name__} has no run file path.")
    return LogicalPath(os.path.relpath(media._path, run.dir))


def _overlay_class_labels(
    media: Media | None,
    image_classes: Classes | None,
) -> dict[int | str, str] | None:
    if isinstance(media, ImageMask):
        # Path-backed and artifact-rehydrated masks never set _val, so image.py
        # guards it with hasattr for the same reason.
        # TODO: Read class labels through an ImageMask accessor instead.
        value = getattr(media, "_val", None)
        if isinstance(value, dict) and isinstance(value.get("class_labels"), dict):
            return value["class_labels"]
        return _image_class_labels(image_classes)
    if isinstance(media, BoundingBoxes2D):
        return _box_class_labels(media, image_classes)
    return None


def _image_class_labels(
    image_classes: Classes | None,
) -> dict[int | str, str] | None:
    if image_classes is None:
        return None
    return {
        class_item["id"]: class_item["name"] for class_item in image_classes._class_set
    }


def _box_class_labels(
    media: BoundingBoxes2D,
    image_classes: Classes | None,
) -> dict[int | str, str] | None:
    class_labels = media._class_labels
    labels_are_generated = all(
        name == f"class_{class_id}" for class_id, name in class_labels.items()
    )
    if not labels_are_generated or image_classes is None:
        return class_labels

    parent_labels = _image_class_labels(image_classes) or {}
    return {
        class_id: parent_labels.get(class_id, name)
        for class_id, name in class_labels.items()
    }
