from __future__ import annotations

import hashlib
import json
import math
from collections.abc import Iterator, Mapping, Sequence
from contextlib import contextmanager
from dataclasses import dataclass
from pathlib import Path
from tempfile import TemporaryDirectory
from typing import Any

try:
    import numpy as np
    import pyarrow as pa
    import pyarrow.parquet as pq
except ImportError as exc:
    raise ImportError(
        "wandb.activations requires optional dependencies. "
        "Install them with: pip install 'wandb[activations]'"
    ) from exc

from wandb.errors.term import termwarn
from wandb.sdk.artifacts.staging import get_staging_dir

from .plan import (
    DEFAULT_PARQUET_COMPRESSION,
    DEFAULT_TRACE_ROW_GROUP_SIZE,
    MAX_REGISTRATION_BYTES,
    CapturePlan,
    _warn_budget,
)
from .segments import Segment

REGISTRATION_FILENAME = "registration.json"

_SEGMENTS_TYPE = pa.list_(
    pa.struct([("name", pa.string()), ("start", pa.int32()), ("end", pa.int32())])
)
PROBES_SCHEMA = pa.schema(
    [
        ("probe_index", pa.int32()),
        ("label", pa.string()),
        ("input_text", pa.string()),
        ("metadata_json", pa.string()),
    ]
)
PROBE_TOKENS_SCHEMA = pa.schema(
    [
        ("probe_index", pa.int32()),
        ("tokens", pa.list_(pa.string())),
        ("segments", _SEGMENTS_TYPE),
    ]
)
STEP_OUTPUTS_SCHEMA = pa.schema(
    [("probe_index", pa.int32()), ("output_sha256", pa.string())]
)
ACTIVATION_TRACES_SCHEMA = pa.schema(
    [
        ("probe_index", pa.int32()),
        ("input_tokens", pa.list_(pa.string())),
        ("input_segments", _SEGMENTS_TYPE),
        ("input_rms", pa.list_(pa.list_(pa.float16()))),
        ("output_tokens", pa.list_(pa.string())),
        ("output_rms", pa.list_(pa.list_(pa.float16()))),
        ("output_logprobs", pa.list_(pa.float16())),
        ("output_entropies", pa.list_(pa.float16())),
        ("output_text", pa.string()),
        ("output_sha256", pa.string()),
    ]
)


@dataclass(frozen=True)
class _PreparedProbe:
    probe_index: int
    label: str
    input_text: str
    metadata_json: str
    tokens: list[str]
    token_ids: list[int]
    segments: list[dict[str, Any]]
    prompt_ids: list[int]


@dataclass(frozen=True)
class _ProbeTrace:
    probe_index: int
    output_text: str
    output_tokens: list[str]
    input_rms: list[np.ndarray]
    output_rms: list[np.ndarray]
    output_logprobs: np.ndarray
    output_entropies: np.ndarray


@dataclass(frozen=True)
class _StageResult:
    stage_dir: Path
    registration: dict[str, Any]
    registration_digest: str
    total_bytes: int
    files: tuple[str, ...]


@dataclass
class PublishResult:
    run_id: str
    target_run: str
    step: int
    artifact_name: str
    artifact_id: str | None
    offline: bool
    total_bytes: int


def _sha256_text(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def _f16_list_array(rows: Sequence[Sequence[float]]) -> pa.Array:
    """Build a `pa.list_(pa.float16())` Arrow array safely across PyArrow versions."""
    offsets = np.empty(len(rows) + 1, dtype=np.int32)
    offsets[0] = 0
    chunks: list[np.ndarray] = []
    cursor = 0
    for i, row in enumerate(rows):
        arr = np.asarray(row, dtype=np.float16)
        if arr.ndim != 1 or not np.isfinite(arr).all():
            raise ValueError(
                "Expected finite float16 values in a one-dimensional array"
            )
        chunks.append(arr)
        cursor += len(arr)
        offsets[i + 1] = cursor
    flat = np.concatenate(chunks) if chunks else np.empty(0, dtype=np.float16)
    return pa.ListArray.from_arrays(
        pa.array(offsets, type=pa.int32()),
        pa.array(flat, type=pa.float16()),
    )


def _f16_nested_list_array(rows: Sequence[Sequence[Sequence[float]]]) -> pa.Array:
    """Build a `pa.list_(pa.list_(pa.float16()))` Arrow array safely."""
    outer_offsets = np.empty(len(rows) + 1, dtype=np.int32)
    outer_offsets[0] = 0
    inner_rows: list[Sequence[float]] = []
    cursor = 0
    for i, matrix in enumerate(rows):
        inner_rows.extend(matrix)
        cursor += len(matrix)
        outer_offsets[i + 1] = cursor
    return pa.ListArray.from_arrays(
        pa.array(outer_offsets, type=pa.int32()),
        _f16_list_array(inner_rows),
    )


def _fill_segment_gaps(
    segments: Sequence[Segment], num_tokens: int
) -> list[dict[str, Any]]:
    end = 0
    for span in segments:
        if not isinstance(span, Segment) or not span.name:
            raise ValueError("Expected a named Segment for each range")
        if not isinstance(span.start, int) or not isinstance(span.end, int):
            raise TypeError("Segment boundaries must be integer token positions")
        if not end <= span.start < span.end:
            raise ValueError(
                "Segment ranges must be non-empty, ordered and non-overlapping"
            )
        end = span.end
    if end > num_tokens:
        raise ValueError("Segment extends past the last input token")

    spans: list[dict[str, Any]] = []
    start = 0
    for span in segments:
        if start < span.start:
            spans.append(vars(Segment("all", start, span.start)))
        spans.append(vars(span))
        start = span.end
    if start < num_tokens:
        spans.append(vars(Segment("all", start, num_tokens)))
    return spans


def _normalize_drift_metric(
    name: Any,
    values: Any,
    *,
    num_layers: int,
) -> tuple[str, list[float | None]]:
    metric_name = str(name).strip()
    if not metric_name:
        raise ValueError("layer_drift metric name must be non-empty")
    vals = list(values)
    if len(vals) != num_layers:
        raise ValueError(
            f"layer_drift metric {metric_name!r} has {len(vals)} values; "
            f"expected {num_layers}"
        )
    clean: list[float | None] = []
    for v in vals:
        if v is None:
            clean.append(None)
            continue
        fv = float(v)
        if not math.isfinite(fv):
            raise ValueError(f"Non-finite layer_drift value in metric {metric_name!r}")
        clean.append(fv)
    return metric_name, clean


def _normalize_layer_drift(
    layer_drift: Sequence[Mapping[str, Any]] | None,
    *,
    step: int,
    num_layers: int,
) -> list[dict[str, Any]]:
    if not layer_drift:
        return []
    normalized: list[dict[str, Any]] = []
    for entry in layer_drift:
        before_step = int(entry["before_step"])
        after_step = int(entry["after_step"])
        if before_step >= after_step or (before_step != step and after_step != step):
            raise ValueError(
                f"Invalid layer_drift pair ({before_step}, {after_step}) for step {step}"
            )
        raw_metrics = entry.get("metrics")
        if not isinstance(raw_metrics, Mapping) or not raw_metrics:
            raise ValueError(
                "layer_drift entry must contain a non-empty metrics mapping"
            )
        metrics = dict(
            _normalize_drift_metric(name, values, num_layers=num_layers)
            for name, values in raw_metrics.items()
        )
        normalized.append(
            {"before_step": before_step, "after_step": after_step, "metrics": metrics}
        )
    return normalized


def compute_alignment_digest(
    capture_site: str, probes: Sequence[_PreparedProbe]
) -> str:
    """Hash capture site, probes, and token/segment spans for cross-step checks."""
    h = hashlib.sha256(json.dumps(capture_site).encode())
    identity = [(p.probe_index, p.label, p.input_text) for p in probes]
    h.update(json.dumps(identity).encode())
    for p in probes:
        h.update(
            json.dumps([p.probe_index, p.token_ids, p.tokens, p.segments]).encode()
        )
    return h.hexdigest()


_SMALL_TABLES = (
    "probes.parquet",
    "probe_tokens.parquet",
    "step_outputs.parquet",
)
_TRACE_REL_PATH = "activation_traces/part-000.parquet"


def _write_small_tables(
    root: Path,
    run_id: str,
    probes: Sequence[_PreparedProbe],
    traces: Sequence[_ProbeTrace],
    output_hashes: Sequence[str],
) -> dict[str, int] | None:
    tables = {
        "probes.parquet": pa.Table.from_pylist(
            [
                {
                    "probe_index": p.probe_index,
                    "label": p.label,
                    "input_text": p.input_text,
                    "metadata_json": p.metadata_json,
                }
                for p in probes
            ],
            schema=PROBES_SCHEMA,
        ),
        "probe_tokens.parquet": pa.Table.from_pylist(
            [
                {
                    "probe_index": p.probe_index,
                    "tokens": p.tokens,
                    "segments": p.segments,
                }
                for p in probes
            ],
            schema=PROBE_TOKENS_SCHEMA,
        ),
        "step_outputs.parquet": pa.table(
            {
                "probe_index": [t.probe_index for t in traces],
                "output_sha256": list(output_hashes),
            },
            schema=STEP_OUTPUTS_SCHEMA,
        ),
    }
    file_sizes: dict[str, int] = {}
    for name in _SMALL_TABLES:
        dest = root / name
        pq.write_table(tables[name], dest, compression=DEFAULT_PARQUET_COMPRESSION)
        file_sizes[name] = dest.stat().st_size
        meta = pq.read_metadata(dest)
        decoded = sum(
            meta.row_group(i).total_byte_size for i in range(meta.num_row_groups)
        )
        if file_sizes[name] > 64 << 20 or decoded > 128 << 20:
            termwarn(
                f"Skipping capture for {run_id}. {name} exceeds the query reader budget."
            )
            return None
    return file_sizes


def _validate_trace_rms_shapes(
    probe: _PreparedProbe, trace: _ProbeTrace, num_layers: int
) -> None:
    for matrix, toks in (
        (trace.input_rms, probe.tokens),
        (trace.output_rms, trace.output_tokens),
    ):
        if len(matrix) and (
            len(matrix) != num_layers or any(len(row) != len(toks) for row in matrix)
        ):
            raise ValueError("Expected RMS shape [layers, tokens]")


def _write_activation_traces(
    root: Path,
    probes: Sequence[_PreparedProbe],
    traces: Sequence[_ProbeTrace],
    output_hashes: Sequence[str],
    num_layers: int,
) -> int:
    trace_dest = root / _TRACE_REL_PATH
    trace_dest.parent.mkdir(parents=True, exist_ok=True)
    rg_size = max(1, DEFAULT_TRACE_ROW_GROUP_SIZE)
    with pq.ParquetWriter(
        trace_dest,
        ACTIVATION_TRACES_SCHEMA,
        compression=DEFAULT_PARQUET_COMPRESSION,
    ) as writer:
        for i in range(0, len(probes), rg_size):
            p_chunk = probes[i : i + rg_size]
            t_chunk = traces[i : i + rg_size]
            h_chunk = output_hashes[i : i + rg_size]
            for p, t in zip(p_chunk, t_chunk, strict=True):
                _validate_trace_rms_shapes(p, t, num_layers)
            batch = pa.table(
                {
                    "probe_index": pa.array(
                        [p.probe_index for p in p_chunk], type=pa.int32()
                    ),
                    "input_tokens": pa.array(
                        [p.tokens for p in p_chunk], type=pa.list_(pa.string())
                    ),
                    "input_segments": pa.array(
                        [p.segments for p in p_chunk], type=_SEGMENTS_TYPE
                    ),
                    "input_rms": _f16_nested_list_array([t.input_rms for t in t_chunk]),
                    "output_tokens": pa.array(
                        [t.output_tokens for t in t_chunk],
                        type=pa.list_(pa.string()),
                    ),
                    "output_rms": _f16_nested_list_array(
                        [t.output_rms for t in t_chunk]
                    ),
                    "output_logprobs": _f16_list_array(
                        [t.output_logprobs for t in t_chunk]
                    ),
                    "output_entropies": _f16_list_array(
                        [t.output_entropies for t in t_chunk]
                    ),
                    "output_text": pa.array(
                        [t.output_text for t in t_chunk], type=pa.string()
                    ),
                    "output_sha256": pa.array(h_chunk, type=pa.string()),
                },
                schema=ACTIVATION_TRACES_SCHEMA,
            )
            writer.write_table(batch, row_group_size=rg_size)
    return trace_dest.stat().st_size


@contextmanager
def stage_checkpoint(
    *,
    run_id: str,
    target_run: str,
    step: int,
    model_id: str,
    model_revision: str,
    layers: Sequence[int],
    capture_site: str,
    probes: Sequence[_PreparedProbe],
    traces: Sequence[_ProbeTrace],
    alignment_digest: str,
    layer_drift: Sequence[Mapping[str, Any]] | None = None,
    label: str | None = None,
    metadata: Mapping[str, Any] | None = None,
    plan: CapturePlan | None = None,
    prior_run_bytes: int = 0,
    stage_dir: str | Path | None = None,
) -> Iterator[_StageResult | None]:
    """Stage the 4 core Parquet tables and registration.json under byte budgets."""
    active_plan = plan or CapturePlan()
    layer_list = [int(x) for x in layers]
    if not capture_site or not layer_list or len(set(layer_list)) != len(layer_list):
        raise ValueError("Expected a capture site and distinct layers")
    if len(probes) != len(traces):
        raise ValueError("Expected one trace per probe")

    validated_drift = _normalize_layer_drift(
        layer_drift, step=step, num_layers=len(layer_list)
    )

    # Prefer disk-backed stage_dir or W&B's artifact staging dir over /tmp (tmpfs).
    base_path = Path(stage_dir) if stage_dir is not None else Path(get_staging_dir())
    base_path.mkdir(parents=True, exist_ok=True)
    with TemporaryDirectory(prefix="wandb-activation-", dir=str(base_path)) as tmp_name:
        root = Path(tmp_name)
        output_hashes = [_sha256_text(t.output_text) for t in traces]
        file_sizes = _write_small_tables(root, run_id, probes, traces, output_hashes)
        if file_sizes is None:
            yield None
            return
        file_sizes[_TRACE_REL_PATH] = _write_activation_traces(
            root, probes, traces, output_hashes, len(layer_list)
        )

        registration: dict[str, Any] = {
            "schema_version": 2,
            "run_id": str(run_id),
            "target_run": target_run or str(run_id),
            "step": int(step),
            "alignment_digest": alignment_digest,
            "model_id": str(model_id),
            "model_revision": str(model_revision),
            "layers": layer_list,
            "capture_site": capture_site,
            "cap_events": [],
            "layer_drift": validated_drift,
            "feature_rankings": [],
        }
        if label is not None:
            registration["label"] = str(label)
        if metadata is not None:
            registration["metadata"] = dict(metadata)

        body = json.dumps(registration, sort_keys=True).encode("utf-8")
        if len(body) > MAX_REGISTRATION_BYTES:
            _warn_budget(
                run_id,
                "registration_bytes",
                MAX_REGISTRATION_BYTES,
                len(body),
                "skipped",
            )
            yield None
            return

        required = (*_SMALL_TABLES, _TRACE_REL_PATH)
        size = len(body) + sum(file_sizes[p] for p in required)
        if size > active_plan.max_capture_bytes:
            _warn_budget(
                run_id, "capture_bytes", active_plan.max_capture_bytes, size, "skipped"
            )
            yield None
            return

        total = int(prior_run_bytes) + size
        if total > active_plan.max_run_bytes:
            _warn_budget(
                run_id, "run_bytes", active_plan.max_run_bytes, total, "skipped"
            )
            yield None
            return

        (root / REGISTRATION_FILENAME).write_bytes(body)
        yield _StageResult(
            stage_dir=root,
            registration=registration,
            registration_digest=hashlib.sha256(body).hexdigest(),
            total_bytes=size,
            files=(*required, REGISTRATION_FILENAME),
        )


def publish_stage(
    *,
    run: Any,
    stage: _StageResult,
    aliases: Sequence[str] | None = None,
    metadata: Mapping[str, Any] | None = None,
    wait: bool = True,
) -> PublishResult:
    """Upload a staged checkpoint via W&B Artifacts (online and offline write path)."""
    import wandb

    reg = stage.registration
    run_id = str(reg["run_id"])
    target_run = str(reg["target_run"])
    step = int(reg["step"])
    name = f"activation-capture-{run_id}-step-{step}"
    artifact_meta: dict[str, Any] = {
        "schema_version": reg["schema_version"],
        "step": step,
        "target_run": target_run,
        "alignment_digest": reg["alignment_digest"],
        "model_id": reg["model_id"],
        "model_revision": reg.get("model_revision", ""),
        "registration_digest": stage.registration_digest,
    }
    if "label" in reg:
        artifact_meta["label"] = reg["label"]
    if metadata:
        artifact_meta["user_metadata"] = dict(metadata)

    art = wandb.Artifact(
        name=name,
        type="activation_capture",
        incremental=False,
        metadata=artifact_meta,
    )
    for rel_path in stage.files:
        art.add_file(str(stage.stage_dir / rel_path), name=rel_path)

    log_kwargs: dict[str, Any] = {"aliases": list(aliases)} if aliases else {}
    logged = run.log_artifact(art, **log_kwargs)

    offline = bool(getattr(run, "offline", False))
    if wait and not offline and hasattr(logged, "wait"):
        logged.wait()

    artifact_id = None if offline else getattr(logged, "id", None)
    return PublishResult(
        run_id=run_id,
        target_run=target_run,
        step=step,
        artifact_name=name,
        artifact_id=str(artifact_id) if artifact_id else None,
        offline=offline,
        total_bytes=stage.total_bytes,
    )
