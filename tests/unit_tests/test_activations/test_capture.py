"""End-to-end unit tests for the user-facing capture() entrypoint."""

from __future__ import annotations

import gc
import json
import shutil
from pathlib import Path
from types import SimpleNamespace
from typing import Any

import numpy as np
import pyarrow.parquet as pq
import pytest
import wandb
from wandb.activations import Message, ProbeSet, capture
from wandb.activations.capture import (
    _RUN_STATES,
    _infer_input_device,
    _linear_cka_distance,
)
from wandb.activations.writer import REGISTRATION_FILENAME

torch = pytest.importorskip("torch")
from torch import nn  # noqa: E402


class _TinyBlock(nn.Module):
    def __init__(self, hidden: int, *, scale: float = 1.0) -> None:
        super().__init__()
        self.proj = nn.Linear(hidden, hidden)
        self.scale = scale

    def forward(self, x: torch.Tensor) -> tuple[torch.Tensor]:
        return (torch.tanh(self.proj(x)) * self.scale,)


class _TinyCausalLM(nn.Module):
    def __init__(
        self,
        vocab: int = 32,
        hidden: int = 8,
        num_layers: int = 3,
        *,
        activation_scale: float = 1.0,
    ) -> None:
        super().__init__()
        self.config = SimpleNamespace(_name_or_path="tiny/lm")
        self.embed = nn.Embedding(vocab, hidden)
        self.model = SimpleNamespace(
            layers=nn.ModuleList(
                [_TinyBlock(hidden, scale=activation_scale) for _ in range(num_layers)]
            )
        )
        self.layers = self.model.layers
        self.lm_head = nn.Linear(hidden, vocab)
        self.last_generate_kwargs: dict[str, Any] = {}
        self.raise_on_generate = False
        self.forced_next_tokens: list[int] | None = None

    def forward(
        self,
        input_ids: torch.Tensor,
        attention_mask: torch.Tensor | None = None,
        use_cache: bool = False,
    ) -> SimpleNamespace:
        h = self.embed(input_ids)
        for block in self.model.layers:
            h = block(h)[0]
        return SimpleNamespace(logits=self.lm_head(h))

    def generate(
        self,
        input_ids: torch.Tensor,
        attention_mask: torch.Tensor | None = None,
        **kwargs: Any,
    ) -> SimpleNamespace:
        self.last_generate_kwargs = dict(kwargs)
        if self.raise_on_generate:
            raise RuntimeError("boom inside generate")

        max_new = int(kwargs.get("max_new_tokens", 2))
        seq = input_ids.clone()
        scores: list[torch.Tensor] = []

        # Step 0: prefill on full prompt.
        out = self.forward(seq, attention_mask=attention_mask)
        next_logits = out.logits[:, -1, :]
        scores.append(next_logits)
        if self.forced_next_tokens is not None:
            next_tok = torch.full(
                (seq.shape[0], 1),
                self.forced_next_tokens[0],
                dtype=torch.long,
                device=seq.device,
            )
        else:
            next_tok = next_logits.argmax(dim=-1, keepdim=True)
        seq = torch.cat([seq, next_tok], dim=-1)

        # Steps 1..max_new-1: decode 1 token at a time (matching HF KV-cache generate).
        for step_idx in range(1, max_new):
            out = self.forward(next_tok)
            next_logits = out.logits[:, -1, :]
            scores.append(next_logits)
            if self.forced_next_tokens is not None and step_idx < len(
                self.forced_next_tokens
            ):
                next_tok = torch.full(
                    (seq.shape[0], 1),
                    self.forced_next_tokens[step_idx],
                    dtype=torch.long,
                    device=seq.device,
                )
            else:
                next_tok = next_logits.argmax(dim=-1, keepdim=True)
            seq = torch.cat([seq, next_tok], dim=-1)

        return SimpleNamespace(sequences=seq, scores=tuple(scores))


class _TinyTokenizer:
    def __init__(
        self,
        *,
        pad_token_id: int | None = 0,
        eos_token_id: int | list[int] = 31,
        mutating_gen_prompt: bool = False,
    ) -> None:
        self.pad_token_id = pad_token_id
        self.eos_token_id = eos_token_id
        self.mutating_gen_prompt = mutating_gen_prompt
        self.padding_side = "right"
        self.seen_chat_kwargs: list[dict[str, Any]] = []
        self._tok_to_id: dict[str, int] = {"<pad>": 0, "<eot>": 30, "<eos>": 31}
        self._id_to_tok: dict[int, str] = {0: "<pad>", 30: "<eot>", 31: "<eos>"}

    def _id(self, tok: str) -> int:
        if tok not in self._tok_to_id:
            idx = len(self._tok_to_id)
            while idx in self._id_to_tok:
                idx += 1
            self._tok_to_id[tok] = idx
            self._id_to_tok[idx] = tok
        return self._tok_to_id[tok]

    def encode(self, text: str, add_special_tokens: bool = True) -> list[int]:
        return [self._id(t) for t in text.split()]

    def __call__(
        self,
        text: str,
        *,
        add_special_tokens: bool = True,
        return_attention_mask: bool = False,
    ) -> dict[str, list[int]]:
        return {"input_ids": self.encode(text, add_special_tokens=add_special_tokens)}

    def apply_chat_template(
        self,
        messages: list[dict[str, str]],
        *,
        tokenize: bool = True,
        add_generation_prompt: bool = False,
        **kwargs: Any,
    ) -> list[int]:
        self.seen_chat_kwargs.append(dict(kwargs))
        toks: list[str] = []
        for m in messages:
            toks.append(f"<{m['role']}>")
            toks.extend(m["content"].split())
        if add_generation_prompt:
            if self.mutating_gen_prompt and toks:
                toks = toks[:-1] + ["<mutated>"]
            else:
                toks.append("<assistant>")
        return [self._id(t) for t in toks]

    def convert_ids_to_tokens(self, ids: list[int]) -> list[str]:
        return [self._id_to_tok.get(i, f"tok_{i}") for i in ids]

    def decode(self, ids: list[int], skip_special_tokens: bool = True) -> str:
        return " ".join(self.convert_ids_to_tokens(ids))


class _CapturingArtifact:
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
        self.id = f"id-{name}"
        self.snapshot_dir: Path | None = None
        self.seen_stage_parent: Path | None = None
        self.waited = False

    def add_file(self, local_path: str, name: str | None = None) -> None:
        src = Path(local_path)
        if self.snapshot_dir is None:
            self.seen_stage_parent = (
                src.parent.parent if "/" in (name or "") else src.parent
            )
            self.snapshot_dir = self.seen_stage_parent.parent / f"snapshot-{self.name}"
            if self.snapshot_dir.exists():
                shutil.rmtree(self.snapshot_dir)
            self.snapshot_dir.mkdir(parents=True, exist_ok=True)
        rel = name or src.name
        dest = self.snapshot_dir / rel
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(src, dest)

    def wait(self) -> _CapturingArtifact:
        self.waited = True
        return self


class _FakeRun:
    def __init__(
        self,
        tmp_path: Path,
        *,
        offline: bool = False,
        disabled: bool = False,
        run_id: str = "run-e2e",
    ) -> None:
        self.id = run_id
        self.entity = "acme"
        self.project = "demo"
        self.path = f"{self.entity}/{self.project}/{run_id}"
        self.offline = offline
        self.disabled = disabled
        sync_dir = tmp_path / f"sync-{run_id}"
        self.dir = str(sync_dir / "files")
        Path(self.dir).mkdir(parents=True, exist_ok=True)
        self.settings = SimpleNamespace(sync_dir=str(sync_dir))
        self.logged: list[tuple[_CapturingArtifact, Any]] = []

    def log_artifact(
        self, artifact: _CapturingArtifact, aliases: Any = None
    ) -> _CapturingArtifact:
        self.logged.append((artifact, aliases))
        return artifact


@pytest.fixture(autouse=True)
def _reset_pooled_state() -> None:
    _RUN_STATES.clear()


def test_capture_end_to_end_two_steps_drift_and_cleanup(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    torch.manual_seed(0)
    model = _TinyCausalLM(num_layers=3)
    model.train()  # Start in train mode to verify restore.
    tokenizer = _TinyTokenizer()

    monkeypatch.setattr(wandb, "Artifact", _CapturingArtifact)
    monkeypatch.setattr(wandb, "run", None)

    run = _FakeRun(tmp_path, offline=False)

    probes = ProbeSet()
    probes.add_text("hello tiny world")
    probes.add_chat(
        [
            Message(role="system", content="be short"),
            Message(role="user", content="say hi"),
        ]
    )

    res0 = capture(
        model=model,
        tokenizer=tokenizer,
        probes=probes,
        step=0,
        layers=[0, 2],
        run=run,
        batch_size=2,
        generate_kwargs={"max_new_tokens": 3},
        chat_template_kwargs={"enable_thinking": False},
        aliases=["baseline"],
        metadata={"phase": "pre"},
    )

    # Verify model state, tokenizer state, and hook cleanup.
    assert model.training is True
    assert tokenizer.padding_side == "right"
    for layer in model.model.layers:
        assert len(layer._forward_hooks) == 0

    # Verify generate_kwargs defaults & pass-through.
    assert model.last_generate_kwargs["do_sample"] is False
    assert model.last_generate_kwargs["max_new_tokens"] == 3
    assert model.last_generate_kwargs["return_dict_in_generate"] is True
    assert model.last_generate_kwargs["output_scores"] is True
    assert any(kw.get("enable_thinking") is False for kw in tokenizer.seen_chat_kwargs)

    # Verify staging lives under <sync_dir>/tmp, NOT inside run.dir (files_dir).
    art0, aliases0 = run.logged[0]
    assert art0.seen_stage_parent is not None
    assert art0.seen_stage_parent.parent == Path(run.settings.sync_dir) / "tmp"
    assert Path(run.dir) not in art0.seen_stage_parent.parents

    assert art0.type == "activation_capture"
    assert aliases0 == ["baseline"]
    assert art0.snapshot_dir is not None
    reg0 = json.loads(
        (art0.snapshot_dir / REGISTRATION_FILENAME).read_text(encoding="utf-8")
    )
    assert reg0["step"] == 0
    assert reg0["target_run"] == "run-e2e"
    assert reg0["layers"] == [0, 2]
    assert reg0["layer_drift"] == []
    assert res0 is not None
    assert res0.artifact_id == art0.id

    traces0 = pq.read_table(
        art0.snapshot_dir / "activation_traces/part-000.parquet"
    ).to_pylist()
    assert len(traces0) == 2
    assert len(traces0[0]["input_rms"]) == 2  # 2 layers
    assert len(traces0[0]["input_rms"][0]) == len(traces0[0]["input_tokens"])
    assert len(traces0[0]["output_tokens"]) == 3
    assert len(traces0[0]["output_rms"]) == 2
    assert len(traces0[0]["output_rms"][0]) == 3
    assert len(traces0[0]["output_logprobs"]) == 3
    assert len(traces0[0]["output_entropies"]) == 3

    # Perturb model weights and run step 75 -> should emit adjacent linear CKA drift.
    with torch.no_grad():
        for p in model.parameters():
            p.add_(0.25 * torch.randn_like(p))

    res75 = capture(
        model=model,
        tokenizer=tokenizer,
        probes=probes,
        step=75,
        layers=[0, 2],
        run=run,
        generate_kwargs={"max_new_tokens": 2},
    )
    assert res75 is not None
    assert res75.step == 75
    art75, _ = run.logged[1]
    assert art75.snapshot_dir is not None
    reg75 = json.loads(
        (art75.snapshot_dir / REGISTRATION_FILENAME).read_text(encoding="utf-8")
    )
    assert len(reg75["layer_drift"]) == 1
    drift_entry = reg75["layer_drift"][0]
    assert drift_entry["before_step"] == 0
    assert drift_entry["after_step"] == 75
    vals = drift_entry["metrics"]["cka_distance"]
    assert len(vals) == 2
    assert all(0.0 <= v <= 1.0 for v in vals)


def test_capture_restores_state_and_removes_hooks_on_error(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    model = _TinyCausalLM(num_layers=2)
    model.train()
    model.raise_on_generate = True
    tokenizer = _TinyTokenizer()

    monkeypatch.setattr(wandb, "Artifact", _CapturingArtifact)
    monkeypatch.setattr(wandb, "run", None)

    run = _FakeRun(tmp_path)
    probes = ProbeSet()
    probes.add_text("trigger error")

    with pytest.raises(RuntimeError, match="boom inside generate"):
        capture(model=model, tokenizer=tokenizer, probes=probes, step=0, run=run)

    assert model.training is True
    assert tokenizer.padding_side == "right"
    for layer in model.model.layers:
        assert len(layer._forward_hooks) == 0


def test_capture_validates_generate_kwargs_and_accepts_jsonl_and_offline(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    model = _TinyCausalLM(num_layers=2)
    tokenizer = _TinyTokenizer()

    monkeypatch.setattr(wandb, "Artifact", _CapturingArtifact)
    monkeypatch.setattr(wandb, "run", None)

    probes = ProbeSet()
    probes.add_text("hello from file")
    jsonl_path = tmp_path / "probes.jsonl"
    probes.to_jsonl(jsonl_path)

    offline_run = _FakeRun(tmp_path, offline=True, run_id="run-offline")
    # Offline runs without an entity expose a 2-segment run.path; default
    # target_run must stay bare run_id so wandb sync to any entity/project works.
    offline_run.path = "demo/run-offline"

    for bad_kwargs, match in (
        ({"return_dict_in_generate": False}, "return_dict_in_generate"),
        ({"output_scores": False}, "output_scores"),
        ({"num_beams": 4}, "num_beams"),
        ({"num_return_sequences": 2}, "num_return_sequences"),
    ):
        with pytest.raises(ValueError, match=match):
            capture(
                model=model,
                tokenizer=tokenizer,
                probes=jsonl_path,
                step=0,
                run=offline_run,
                generate_kwargs=bad_kwargs,
            )

    res = capture(
        model=model,
        tokenizer=tokenizer,
        probes=jsonl_path,
        step=0,
        run=offline_run,
        generate_kwargs={"max_new_tokens": 2},
    )
    assert res is not None
    assert res.offline is True
    assert res.artifact_id is None
    art, _ = offline_run.logged[0]
    assert art.waited is False
    assert art.snapshot_dir is not None
    reg_offline = json.loads(
        (art.snapshot_dir / REGISTRATION_FILENAME).read_text(encoding="utf-8")
    )
    assert reg_offline["target_run"] == "run-offline"


def test_capture_clamps_fp16_overflow_and_handles_nonfinite_cka(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    # Scale activations past fp16 max (65504) to simulate bf16 outlier channels.
    model = _TinyCausalLM(num_layers=2, activation_scale=1e6)
    tokenizer = _TinyTokenizer()
    monkeypatch.setattr(wandb, "Artifact", _CapturingArtifact)
    monkeypatch.setattr(wandb, "run", None)

    run = _FakeRun(tmp_path, run_id="run-overflow")
    probes = ProbeSet()
    probes.add_text("outlier one")
    probes.add_text("outlier two")

    res = capture(
        model=model,
        tokenizer=tokenizer,
        probes=probes,
        step=0,
        run=run,
        generate_kwargs={"max_new_tokens": 2},
    )
    assert res is not None
    art, _ = run.logged[0]
    assert art.snapshot_dir is not None
    traces = pq.read_table(
        art.snapshot_dir / "activation_traces/part-000.parquet"
    ).to_pylist()
    assert all(np.isfinite(row).all() for row in traces[0]["input_rms"])

    # Non-finite CKA inputs must return None rather than silently clamping NaN to 0.0.
    bad = np.array([[1.0, float("nan")], [2.0, 3.0]])
    good = np.array([[1.0, 2.0], [3.0, 4.0]])
    assert _linear_cka_distance(bad, good) is None


def test_capture_handles_list_eos_token_id_and_missing_pad_token_id(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    # Llama-3 style: pad_token_id=None and eos_token_id=[31, 30].
    model = _TinyCausalLM(num_layers=2)
    model.forced_next_tokens = [5, 30, 7, 8]  # Hits secondary EOS token 30 at index 1.
    tokenizer = _TinyTokenizer(pad_token_id=None, eos_token_id=[31, 30])

    monkeypatch.setattr(wandb, "Artifact", _CapturingArtifact)
    monkeypatch.setattr(wandb, "run", None)

    run = _FakeRun(tmp_path, run_id="run-llama3-eos")
    probes = ProbeSet()
    probes.add_text("llama eos test")

    res = capture(
        model=model,
        tokenizer=tokenizer,
        probes=probes,
        step=0,
        run=run,
        generate_kwargs={"max_new_tokens": 4},
    )
    assert res is not None
    assert model.last_generate_kwargs["pad_token_id"] == 31
    art, _ = run.logged[0]
    assert art.snapshot_dir is not None
    traces = pq.read_table(
        art.snapshot_dir / "activation_traces/part-000.parquet"
    ).to_pylist()
    # Trimmed immediately after secondary EOS token 30 -> 2 output tokens total.
    assert len(traces[0]["output_tokens"]) == 2
    assert len(traces[0]["output_rms"][0]) == 2


def test_capture_rejects_chat_template_mutating_prefix_on_generation_prompt(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    model = _TinyCausalLM(num_layers=2)
    tokenizer = _TinyTokenizer(mutating_gen_prompt=True)
    monkeypatch.setattr(wandb, "Artifact", _CapturingArtifact)
    monkeypatch.setattr(wandb, "run", None)

    run = _FakeRun(tmp_path, run_id="run-bad-chat")
    probes = ProbeSet()
    probes.add_chat([Message(role="user", content="hello world")])

    with pytest.raises(
        ValueError, match="add_generation_prompt=True modified earlier tokens"
    ):
        capture(model=model, tokenizer=tokenizer, probes=probes, step=0, run=run)


def test_infer_input_device_prefers_model_device_and_handles_empty_params() -> None:
    sharded = SimpleNamespace(device="cuda:1", parameters=lambda: iter([]))
    assert _infer_input_device(sharded) == "cuda:1"

    empty = SimpleNamespace(parameters=lambda: iter([]))
    assert _infer_input_device(empty) == "cpu"


def test_capture_unwraps_peft_ddp_style_wrapper(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    inner = _TinyCausalLM(num_layers=2)
    wrapper = SimpleNamespace(
        base_model=SimpleNamespace(model=inner),
        config=inner.config,
        training=False,
        eval=inner.eval,
        train=inner.train,
        parameters=inner.parameters,
        generate=inner.generate,
        __call__=inner.__call__,
    )
    tokenizer = _TinyTokenizer()
    monkeypatch.setattr(wandb, "Artifact", _CapturingArtifact)
    monkeypatch.setattr(wandb, "run", None)

    run = _FakeRun(tmp_path, run_id="run-peft")
    probes = ProbeSet()
    probes.add_text("peft test")

    res = capture(
        model=wrapper,
        tokenizer=tokenizer,
        probes=probes,
        step=0,
        run=run,
        generate_kwargs={"max_new_tokens": 1},
    )
    assert res is not None
    assert res.step == 0
    for layer in inner.model.layers:
        assert len(layer._forward_hooks) == 0


def test_capture_noop_when_run_is_disabled(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    model = _TinyCausalLM(num_layers=2)
    model.raise_on_generate = True  # Would crash if forward/generate ran.
    tokenizer = _TinyTokenizer()
    monkeypatch.setattr(wandb, "Artifact", _CapturingArtifact)

    disabled_run = _FakeRun(tmp_path, disabled=True, run_id="run-disabled")
    probes = ProbeSet()
    probes.add_text("should never run")

    res = capture(
        model=model, tokenizer=tokenizer, probes=probes, step=0, run=disabled_run
    )
    assert res is None
    assert disabled_run.logged == []

    # Also verify real NoopRun (mode="disabled") works cleanly with capture().
    with wandb.init(mode="disabled"):
        assert capture(model=model, tokenizer=tokenizer, probes=probes, step=0) is None


def test_capture_gc_scoped_run_state(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    model = _TinyCausalLM(num_layers=2)
    tokenizer = _TinyTokenizer()
    monkeypatch.setattr(wandb, "Artifact", _CapturingArtifact)
    monkeypatch.setattr(wandb, "run", None)

    probes = ProbeSet()
    probes.add_text("first run")
    probes.add_text("second probe")

    run1 = _FakeRun(tmp_path, run_id="run-gc-1")
    res1 = capture(
        model=model,
        tokenizer=tokenizer,
        probes=probes,
        step=0,
        run=run1,
        generate_kwargs={"max_new_tokens": 1},
    )
    assert res1 is not None
    assert res1.run_id == "run-gc-1"
    assert run1 in _RUN_STATES

    # Separate run instance starts with fresh CKA state (no bleed from run1).
    run2 = _FakeRun(tmp_path, run_id="run-gc-2")
    res2 = capture(
        model=model,
        tokenizer=tokenizer,
        probes=probes,
        step=10,
        run=run2,
        generate_kwargs={"max_new_tokens": 1},
    )
    assert res2 is not None
    art2, _ = run2.logged[0]
    assert art2.snapshot_dir is not None
    reg2 = json.loads(
        (art2.snapshot_dir / REGISTRATION_FILENAME).read_text(encoding="utf-8")
    )
    assert reg2["layer_drift"] == []

    # Deleting run1 releases its WeakKeyDictionary entry on GC.
    del run1
    gc.collect()
    assert len(_RUN_STATES) == 1
    assert run2 in _RUN_STATES
