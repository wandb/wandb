"""Unit tests for stage_checkpoint, publish_stage, registration.json, and byte budgets."""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any

import numpy as np
import pyarrow.parquet as pq
import pytest
import wandb
from wandb import activations
from wandb.activations.plan import MAX_REGISTRATION_BYTES, CapturePlan
from wandb.activations.segments import Segment
from wandb.activations.writer import (
    REGISTRATION_FILENAME,
    _fill_segment_gaps,
    _PreparedProbe,
    _ProbeTrace,
    compute_alignment_digest,
    publish_stage,
    stage_checkpoint,
)


def _sample_probes_and_traces() -> tuple[list[_PreparedProbe], list[_ProbeTrace]]:
    probes = [
        _PreparedProbe(
            probe_index=0,
            label="probe-0",
            input_text="hello world",
            metadata_json='{"split": "a"}',
            tokens=["hello", "world"],
            token_ids=[1, 2],
            segments=_fill_segment_gaps([Segment("user", 0, 2)], 2),
            prompt_ids=[1, 2],
        ),
        _PreparedProbe(
            probe_index=1,
            label="probe-1",
            input_text="foo bar",
            metadata_json='{"split": "b"}',
            tokens=["foo", "bar"],
            token_ids=[3, 4],
            segments=_fill_segment_gaps(
                [Segment("system", 0, 1), Segment("user", 1, 2)], 2
            ),
            prompt_ids=[3, 4],
        ),
    ]
    traces = [
        _ProbeTrace(
            probe_index=0,
            output_text="hi",
            output_tokens=["hi"],
            input_rms=[
                np.array([1.0, 2.0], dtype=np.float16),
                np.array([3.0, 4.0], dtype=np.float16),
            ],
            output_rms=[
                np.array([0.5], dtype=np.float16),
                np.array([1.5], dtype=np.float16),
            ],
            output_logprobs=np.array([-0.2], dtype=np.float16),
            output_entropies=np.array([0.4], dtype=np.float16),
        ),
        _ProbeTrace(
            probe_index=1,
            output_text="baz",
            output_tokens=["baz"],
            input_rms=[
                np.array([1.5, 2.5], dtype=np.float16),
                np.array([3.5, 4.5], dtype=np.float16),
            ],
            output_rms=[
                np.array([0.7], dtype=np.float16),
                np.array([1.7], dtype=np.float16),
            ],
            output_logprobs=np.array([-0.3], dtype=np.float16),
            output_entropies=np.array([0.6], dtype=np.float16),
        ),
    ]
    return probes, traces


class _FakeArtifact:
    def __init__(
        self,
        name: str,
        type: str,
        *,
        incremental: bool = True,
        metadata: dict[str, Any] | None = None,
    ) -> None:
        self.name = name
        self.type = type
        self.incremental = incremental
        self.metadata = metadata or {}
        self.id = "art-123"
        self.added_files: dict[str, str] = {}
        self.waited = False

    def add_file(self, local_path: str, name: str | None = None) -> None:
        self.added_files[name or Path(local_path).name] = local_path

    def wait(self) -> _FakeArtifact:
        self.waited = True
        return self


class _FakeRun:
    def __init__(self, *, offline: bool = False) -> None:
        self.id = "run-abc"
        self.path = "acme/demo/run-abc"
        self.offline = offline
        self.logged: list[tuple[_FakeArtifact, Any]] = []

    def log_artifact(
        self, artifact: _FakeArtifact, aliases: Any = None
    ) -> _FakeArtifact:
        self.logged.append((artifact, aliases))
        return artifact


def test_public_api_surface_is_narrow() -> None:
    assert "capture" in activations.__all__
    assert "ProbeSet" in activations.__all__
    assert "PublishResult" in activations.__all__
    assert "stage_checkpoint" not in activations.__all__
    assert "publish_stage" not in activations.__all__


def test_stage_dir_prefers_explicit_then_artifact_staging_dir(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    probes, traces = _sample_probes_and_traces()
    digest = compute_alignment_digest("resid_post", probes)

    explicit = tmp_path / "explicit"
    with stage_checkpoint(
        run_id="r1",
        target_run="acme/demo/r1",
        step=0,
        model_id="m",
        model_revision="",
        layers=[0, 1],
        capture_site="resid_post",
        probes=probes,
        traces=traces,
        alignment_digest=digest,
        stage_dir=explicit,
    ) as staged:
        assert staged is not None
        assert staged.stage_dir.parent == explicit

    data_dir = tmp_path / "wandb_data"
    monkeypatch.setenv("WANDB_DATA_DIR", str(data_dir))
    with stage_checkpoint(
        run_id="r1",
        target_run="acme/demo/r1",
        step=0,
        model_id="m",
        model_revision="",
        layers=[0, 1],
        capture_site="resid_post",
        probes=probes,
        traces=traces,
        alignment_digest=digest,
    ) as staged:
        assert staged is not None
        assert staged.stage_dir.parent == data_dir / "artifacts" / "staging"


def test_core_tables_registration_and_publish_online_offline(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setattr(wandb, "Artifact", _FakeArtifact)
    probes, traces = _sample_probes_and_traces()
    digest = compute_alignment_digest("resid_post", probes)

    with stage_checkpoint(
        run_id="run-123",
        target_run="acme/demo/run-123",
        step=50,
        model_id="demo/model",
        model_revision="rev1",
        layers=[0, 1],
        capture_site="resid_post",
        probes=probes,
        traces=traces,
        alignment_digest=digest,
        layer_drift=[
            {
                "before_step": 0,
                "after_step": 50,
                "metrics": {"cka_distance": [0.12, 0.34]},
            }
        ],
        stage_dir=tmp_path,
    ) as staged:
        assert staged is not None
        reg_path = staged.stage_dir / REGISTRATION_FILENAME
        assert reg_path.exists()
        assert not (staged.stage_dir / "capture-manifest.json").exists()
        assert staged.files == (
            "probes.parquet",
            "probe_tokens.parquet",
            "step_outputs.parquet",
            "activation_traces/part-000.parquet",
            REGISTRATION_FILENAME,
        )

        reg = json.loads(reg_path.read_text(encoding="utf-8"))
        assert reg["schema_version"] == 2
        assert reg["alignment_digest"] == digest
        assert reg["feature_rankings"] == []
        assert reg["layer_drift"] == [
            {
                "before_step": 0,
                "after_step": 50,
                "metrics": {"cka_distance": [0.12, 0.34]},
            }
        ]

        traces_pf = pq.ParquetFile(
            staged.stage_dir / "activation_traces/part-000.parquet"
        )
        assert traces_pf.metadata.num_rows == 2
        assert traces_pf.num_row_groups == 2

        online_run = _FakeRun(offline=False)
        res = publish_stage(
            run=online_run,
            stage=staged,
            aliases=["baseline"],
            metadata={"tag": "smoke"},
        )
        assert res.artifact_id == "art-123"
        assert res.offline is False
        art, aliases = online_run.logged[0]
        assert art.type == "activation_capture"
        assert art.incremental is False
        assert art.waited is True
        assert aliases == ["baseline"]
        assert art.metadata["user_metadata"] == {"tag": "smoke"}
        assert REGISTRATION_FILENAME in art.added_files

        offline_run = _FakeRun(offline=True)
        res_off = publish_stage(run=offline_run, stage=staged)
        assert res_off.offline is True
        assert res_off.artifact_id is None
        assert offline_run.logged[0][0].waited is False


def test_budget_skips_capture_when_over_limit(tmp_path: Path) -> None:
    probes, traces = _sample_probes_and_traces()
    digest = compute_alignment_digest("resid_post", probes)

    with stage_checkpoint(
        run_id="r-over-capture",
        target_run="acme/demo/r-over-capture",
        step=20,
        model_id="m",
        model_revision="",
        layers=[0, 1],
        capture_site="resid_post",
        probes=probes,
        traces=traces,
        alignment_digest=digest,
        plan=CapturePlan(max_capture_bytes=1, max_run_bytes=100_000),
        stage_dir=tmp_path,
    ) as staged:
        assert staged is None

    with stage_checkpoint(
        run_id="r-over-run",
        target_run="acme/demo/r-over-run",
        step=20,
        model_id="m",
        model_revision="",
        layers=[0, 1],
        capture_site="resid_post",
        probes=probes,
        traces=traces,
        alignment_digest=digest,
        plan=CapturePlan(max_capture_bytes=100_000, max_run_bytes=100_000),
        prior_run_bytes=100_000,
        stage_dir=tmp_path,
    ) as staged:
        assert staged is None

    with stage_checkpoint(
        run_id="r-over-reg",
        target_run="acme/demo/r-over-reg",
        step=20,
        model_id="m",
        model_revision="",
        layers=[0, 1],
        capture_site="resid_post",
        probes=probes,
        traces=traces,
        alignment_digest=digest,
        metadata={"blob": "x" * (MAX_REGISTRATION_BYTES + 1024)},
        stage_dir=tmp_path,
    ) as staged:
        assert staged is None


def test_layer_drift_validation(tmp_path: Path) -> None:
    probes, traces = _sample_probes_and_traces()
    digest = compute_alignment_digest("resid_post", probes)

    for bad_drift, match in (
        (
            [{"before_step": 10, "after_step": 10, "metrics": {"x": [0.1, 0.2]}}],
            "Invalid layer_drift pair",
        ),
        ([{"before_step": 0, "after_step": 10, "metrics": {"x": [0.1]}}], "expected 2"),
        (
            [
                {
                    "before_step": 0,
                    "after_step": 10,
                    "metrics": {"x": [float("nan"), 0.2]},
                }
            ],
            "finite",
        ),
    ):
        with pytest.raises(ValueError, match=match):
            with stage_checkpoint(
                run_id="r1",
                target_run="acme/demo/r1",
                step=10,
                model_id="m",
                model_revision="",
                layers=[0, 1],
                capture_site="resid_post",
                probes=probes,
                traces=traces,
                alignment_digest=digest,
                layer_drift=bad_drift,
                stage_dir=tmp_path,
            ):
                pass
