from __future__ import annotations

import json
import math
from collections.abc import Mapping, Sequence
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, cast
from weakref import WeakKeyDictionary

try:
    import numpy as np
except ImportError as exc:
    raise ImportError(
        "wandb.activations requires optional dependencies. "
        "Install them with: pip install 'wandb[activations]'"
    ) from exc

from .plan import CapturePlan
from .probes import Message, ProbeRow, ProbeSet
from .segments import Segment, tokenize_chat_messages
from .writer import (
    PublishResult,
    _fill_segment_gaps,
    _PreparedProbe,
    _ProbeTrace,
    compute_alignment_digest,
    publish_stage,
    stage_checkpoint,
)

_FP16_MAX = 65504.0
_DEFAULT_CAPTURE_SITE = "resid_post"


@dataclass
class _RunCaptureState:
    published_bytes: dict[str, int] = field(default_factory=dict)
    pooled_state: dict[tuple[str, str], tuple[int, dict[int, np.ndarray]]] = field(
        default_factory=dict
    )


# Scoped to each Run instance so pooled CKA vectors and byte counters are freed
# automatically when the run finishes and is garbage-collected.
_RUN_STATES: WeakKeyDictionary[Any, _RunCaptureState] = WeakKeyDictionary()


def _get_run_state(run: Any) -> _RunCaptureState:
    try:
        state = _RUN_STATES.get(run)
        if state is None:
            state = _RunCaptureState()
            _RUN_STATES[run] = state
    except TypeError:
        return _RunCaptureState()
    else:
        return state


def _resolve_probes(
    probes: ProbeSet | str | Path, *, run: Any | None = None
) -> ProbeSet:
    if isinstance(probes, ProbeSet):
        if len(probes) == 0:
            raise ValueError("Cannot capture with an empty ProbeSet")
        return probes
    if isinstance(probes, Path):
        return ProbeSet.from_jsonl(probes)
    if isinstance(probes, str):
        candidate = Path(probes)
        if candidate.is_file():
            return ProbeSet.from_jsonl(candidate)
        return ProbeSet.load(probes, run=run)
    raise TypeError(
        f"Expected ProbeSet, JSONL path, or W&B Artifact ref; got {type(probes).__name__}"
    )


_LAYER_ATTR_CHAINS = (
    ("model", "layers"),
    ("transformer", "h"),
    ("gpt_neox", "layers"),
    ("decoder", "layers"),
    ("layers",),
)


def _get_attr_chain(obj: Any, chain: tuple[str, ...]) -> Any:
    for name in chain:
        obj = getattr(obj, name, None)
        if obj is None:
            return None
    return obj


def _resolve_transformer_layers(model: Any) -> Sequence[Any]:
    """Locate transformer decoder blocks across common HuggingFace and PEFT wrappers."""
    cur = model
    for _ in range(4):
        for attr_chain in _LAYER_ATTR_CHAINS:
            obj = _get_attr_chain(cur, attr_chain)
            if (
                obj is not None
                and hasattr(obj, "__len__")
                and hasattr(obj, "__getitem__")
            ):
                return obj
        # Unwrap PEFT / DDP / FSDP wrappers.
        unwrapped = (
            getattr(cur, "module", None)
            or getattr(cur, "base_model", None)
            or getattr(cur, "model", None)
        )
        if unwrapped is None or unwrapped is cur:
            break
        cur = unwrapped
    raise ValueError(
        "Could not locate transformer layers on model. Pass a standard HuggingFace causal LM."
    )


def _infer_model_identity(model: Any) -> tuple[str, str]:
    config = getattr(model, "config", None)
    model_id = str(
        getattr(config, "_name_or_path", "")
        or getattr(model, "name_or_path", "")
        or type(model).__name__
    )
    revision = str(getattr(config, "_commit_hash", "") or "")
    return model_id, revision


def _infer_input_device(model: Any) -> Any:
    """Resolve the device for input_ids, handling device_map='auto' and sharded models."""
    model_device = getattr(model, "device", None)
    if model_device is not None and str(model_device) != "meta":
        return model_device

    get_emb = getattr(model, "get_input_embeddings", None)
    if callable(get_emb):
        emb = get_emb()
        weight = getattr(emb, "weight", None)
        if weight is not None and str(weight.device) != "meta":
            return weight.device

    if hasattr(model, "parameters"):
        first_param = next(iter(model.parameters()), None)
        if first_param is not None and str(first_param.device) != "meta":
            return first_param.device

    return "cpu"


def _normalize_token_ids(value: Any) -> list[int]:
    if value is None:
        return []
    if isinstance(value, int):
        return [value]
    if isinstance(value, Sequence) and not isinstance(value, (str, bytes)):
        return [int(v) for v in value if isinstance(v, int)]
    return []


def _resolve_eos_and_pad_ids(tokenizer: Any, model: Any) -> tuple[set[int], int]:
    eos_ordered: list[int] = []
    for source in (
        getattr(tokenizer, "eos_token_id", None),
        getattr(getattr(model, "generation_config", None), "eos_token_id", None),
    ):
        for tid in _normalize_token_ids(source):
            if tid not in eos_ordered:
                eos_ordered.append(tid)

    pad_token_id = getattr(tokenizer, "pad_token_id", None)
    if not isinstance(pad_token_id, int):
        pad_token_id = eos_ordered[0] if eos_ordered else 0
    return set(eos_ordered), pad_token_id


def _resolve_stage_dir(run: Any) -> Path | None:
    """Stage under `<sync_dir>/tmp` (disk-backed, outside `files_dir` sync watcher)."""
    settings = getattr(run, "settings", None)
    sync_dir = getattr(settings, "sync_dir", None) if settings is not None else None
    if sync_dir:
        return Path(sync_dir) / "tmp"
    return None


def _validate_generate_kwargs(
    generate_kwargs: Mapping[str, Any] | None,
) -> dict[str, Any]:
    kwargs = dict(generate_kwargs or {})
    if kwargs.get("return_dict_in_generate") is False:
        raise ValueError(
            "capture() requires return_dict_in_generate=True to record output traces"
        )
    if kwargs.get("output_scores") is False:
        raise ValueError(
            "capture() requires output_scores=True to record output logprobs and entropies"
        )
    if int(kwargs.get("num_beams", 1)) > 1:
        raise ValueError("capture() does not support num_beams > 1")
    if int(kwargs.get("num_return_sequences", 1)) > 1:
        raise ValueError("capture() does not support num_return_sequences > 1")
    kwargs.setdefault("do_sample", False)
    kwargs.setdefault("max_new_tokens", 256)
    kwargs["return_dict_in_generate"] = True
    kwargs["output_scores"] = True
    return kwargs


def _linear_cka_distance(x: np.ndarray, y: np.ndarray) -> float | None:
    """Compute 1 - linear_CKA(X, Y) in float64 from [N, D] probe representations."""
    x64 = np.asarray(x, dtype=np.float64)
    y64 = np.asarray(y, dtype=np.float64)
    if (
        x64.shape != y64.shape
        or x64.ndim != 2
        or x64.shape[0] < 2
        or not np.isfinite(x64).all()
        or not np.isfinite(y64).all()
    ):
        return None
    xc = x64 - x64.mean(axis=0, keepdims=True)
    yc = y64 - y64.mean(axis=0, keepdims=True)
    # Gram-space equivalence avoids D x D allocation when D >> N.
    gx = xc @ xc.T
    gy = yc @ yc.T
    hsic_xy = float(np.sum(gx * gy))
    norm_x = float(np.sqrt(np.sum(gx * gx)))
    norm_y = float(np.sqrt(np.sum(gy * gy)))
    if norm_x == 0.0 or norm_y == 0.0:
        return None
    ratio = hsic_xy / (norm_x * norm_y)
    if not math.isfinite(ratio):
        return None
    cka = max(0.0, min(1.0, ratio))
    return float(1.0 - cka)


def _prepare_probe(
    probe_index: int,
    row: ProbeRow,
    tokenizer: Any,
    chat_template_kwargs: Mapping[str, Any] | None,
) -> _PreparedProbe:
    label = row.get("label") or row.get("id") or f"probe-{probe_index}"
    meta = dict(row.get("metadata") or {})
    if "id" in row:
        meta.setdefault("id", row["id"])

    if "messages" in row:
        messages = cast(list[Message], row["messages"])
        token_ids, tokens, segments = tokenize_chat_messages(
            messages,
            tokenizer,
            chat_template_kwargs=chat_template_kwargs,
        )
        gen_extra = dict(chat_template_kwargs or {})
        gen_extra.pop("tokenize", None)
        gen_extra.pop("return_dict", None)
        gen_extra.setdefault("add_generation_prompt", True)
        prompt_ids = list(
            tokenizer.apply_chat_template(
                messages,
                tokenize=True,
                return_dict=False,
                **gen_extra,
            )
        )
        if prompt_ids[: len(token_ids)] != token_ids:
            raise ValueError(
                "Chat template with add_generation_prompt=True modified earlier tokens; "
                "cannot align input RMS to message segments."
            )
        input_text = "\n".join(f"{m['role']}: {m['content']}" for m in messages)
    else:
        input_text = row["text"]
        encoded = tokenizer(
            input_text, add_special_tokens=True, return_attention_mask=False
        )
        token_ids = [int(t) for t in encoded["input_ids"]]
        tokens = list(tokenizer.convert_ids_to_tokens(token_ids))
        segments = [Segment("all", 0, len(token_ids))] if token_ids else []
        prompt_ids = token_ids

    return _PreparedProbe(
        probe_index=probe_index,
        label=label,
        input_text=input_text,
        metadata_json=json.dumps(meta, sort_keys=True),
        tokens=[str(t) for t in tokens],
        token_ids=token_ids,
        segments=_fill_segment_gaps(segments, len(tokens)),
        prompt_ids=prompt_ids,
    )


def _to_finite_fp16_numpy(tensor: Any) -> np.ndarray:
    """Clamp tensors to float16 range before casting to prevent inf overflow."""
    import torch

    clamped = tensor.detach().float().clamp(min=-_FP16_MAX, max=_FP16_MAX)
    return clamped.to(torch.float16).cpu().numpy()


def _compute_step_logprobs_and_entropies(
    scores: Sequence[Any],
    sequences: Any,
    *,
    batch_len: int,
    max_len: int,
) -> tuple[np.ndarray, np.ndarray]:
    """Compute per-step logprob and entropy on the fly and discard vocab logits."""
    import torch

    num_gen_steps = len(scores)
    step_logprobs = np.zeros((batch_len, num_gen_steps), dtype=np.float16)
    step_entropies = np.zeros((batch_len, num_gen_steps), dtype=np.float16)
    for t, logits_t in enumerate(scores):
        log_probs = torch.log_softmax(logits_t.detach().float(), dim=-1)
        probs = log_probs.exp()
        ent = -(probs * log_probs).sum(dim=-1)
        chosen_ids = sequences[:, max_len + t].to(log_probs.device)
        chosen_lp = log_probs.gather(-1, chosen_ids.unsqueeze(-1)).squeeze(-1)
        step_logprobs[:, t] = _to_finite_fp16_numpy(chosen_lp)
        step_entropies[:, t] = _to_finite_fp16_numpy(ent)
        del log_probs, probs, ent, chosen_lp
    return step_logprobs, step_entropies


def _trim_to_eos(gen_token_ids: list[int], eos_ids: set[int]) -> list[int]:
    if not eos_ids:
        return gen_token_ids
    for idx_tok, tok_id in enumerate(gen_token_ids):
        if tok_id in eos_ids:
            return gen_token_ids[: idx_tok + 1]
    return gen_token_ids


def _slice_output_rms(
    local_i: int,
    actual_gen_len: int,
    selected_layers: list[int],
    batch_decode_rms: dict[int, list[np.ndarray]],
) -> list[np.ndarray]:
    if actual_gen_len <= 0:
        return []
    matrix: list[np.ndarray] = []
    for layer_idx in selected_layers:
        decode_steps = batch_decode_rms[layer_idx]
        if len(decode_steps) >= actual_gen_len:
            vec = np.asarray(
                [decode_steps[t][local_i] for t in range(actual_gen_len)],
                dtype=np.float16,
            )
        else:
            vec = np.zeros(actual_gen_len, dtype=np.float16)
        matrix.append(vec)
    return matrix


def _build_batch_traces(
    *,
    probes_chunk: Sequence[_PreparedProbe],
    max_len: int,
    sequences: Any,
    num_gen_steps: int,
    step_logprobs: np.ndarray,
    step_entropies: np.ndarray,
    selected_layers: list[int],
    batch_prefill_rms: dict[int, np.ndarray | None],
    batch_decode_rms: dict[int, list[np.ndarray]],
    tokenizer: Any,
    eos_ids: set[int],
) -> list[_ProbeTrace]:
    """Slice aligned input/output RMS, logprobs, and entropies for a micro-batch."""
    traces: list[_ProbeTrace] = []
    for local_i, probe in enumerate(probes_chunk):
        in_token_count = len(probe.tokens)
        pad_len = max_len - len(probe.prompt_ids)

        input_rms_matrix: list[np.ndarray] = []
        for layer_idx in selected_layers:
            prefill_arr = batch_prefill_rms[layer_idx]
            assert prefill_arr is not None
            input_rms_matrix.append(
                prefill_arr[local_i, pad_len : pad_len + in_token_count]
            )

        raw_gen_ids = sequences[local_i, max_len : max_len + num_gen_steps].tolist()
        gen_token_ids = _trim_to_eos(raw_gen_ids, eos_ids)
        actual_gen_len = len(gen_token_ids)

        out_tokens = (
            list(tokenizer.convert_ids_to_tokens(gen_token_ids))
            if gen_token_ids
            else []
        )
        out_text = (
            tokenizer.decode(gen_token_ids, skip_special_tokens=True)
            if gen_token_ids
            else ""
        )
        output_rms_matrix = _slice_output_rms(
            local_i, actual_gen_len, selected_layers, batch_decode_rms
        )

        traces.append(
            _ProbeTrace(
                probe_index=probe.probe_index,
                output_text=out_text,
                output_tokens=[str(t) for t in out_tokens],
                input_rms=input_rms_matrix,
                output_rms=output_rms_matrix,
                output_logprobs=step_logprobs[local_i, :actual_gen_len],
                output_entropies=step_entropies[local_i, :actual_gen_len],
            )
        )
    return traces


def _compute_adjacent_cka_drift(
    *,
    state_store: dict[tuple[str, str], tuple[int, dict[int, np.ndarray]]],
    state_key: tuple[str, str],
    step: int,
    selected_layers: list[int],
    pooled_mats: dict[int, np.ndarray],
) -> list[dict[str, Any]]:
    """Compute adjacent-step linear CKA drift if an earlier checkpoint is cached."""
    layer_drift: list[dict[str, Any]] = []
    prev = state_store.get(state_key)
    if prev is not None:
        prev_step, prev_mats = prev
        if prev_step != step:
            before_step, after_step = (
                (prev_step, step) if prev_step < step else (step, prev_step)
            )
            before_mats, after_mats = (
                (prev_mats, pooled_mats)
                if prev_step < step
                else (pooled_mats, prev_mats)
            )
            cka_values = [
                _linear_cka_distance(before_mats[layer_idx], after_mats[layer_idx])
                if layer_idx in before_mats and layer_idx in after_mats
                else None
                for layer_idx in selected_layers
            ]
            layer_drift.append(
                {
                    "before_step": before_step,
                    "after_step": after_step,
                    "metrics": {"cka_distance": cka_values},
                }
            )
    state_store[state_key] = (step, pooled_mats)
    return layer_drift


@dataclass
class _HookBuffers:
    capturing: bool = False
    prefill_rms: dict[int, np.ndarray | None] = field(default_factory=dict)
    decode_rms: dict[int, list[np.ndarray]] = field(default_factory=dict)
    pooled: dict[int, np.ndarray | None] = field(default_factory=dict)

    @classmethod
    def for_layers(cls, selected_layers: Sequence[int]) -> _HookBuffers:
        return cls(
            prefill_rms={layer_idx: None for layer_idx in selected_layers},
            decode_rms={layer_idx: [] for layer_idx in selected_layers},
            pooled={layer_idx: None for layer_idx in selected_layers},
        )

    def reset_batch(self) -> None:
        for layer_idx in self.prefill_rms:
            self.prefill_rms[layer_idx] = None
            self.pooled[layer_idx] = None
            self.decode_rms[layer_idx].clear()


def _make_capture_hook(buffers: _HookBuffers, layer_idx: int) -> Any:
    def hook(_module: Any, _inp: Any, out: Any) -> None:
        if not buffers.capturing:
            return
        hidden = out[0] if isinstance(out, tuple) else out
        rms = _to_finite_fp16_numpy(hidden.detach().float().pow(2).mean(dim=-1).sqrt())
        if buffers.prefill_rms[layer_idx] is None:
            buffers.prefill_rms[layer_idx] = rms
            buffers.pooled[layer_idx] = _to_finite_fp16_numpy(hidden[:, -1, :])
        buffers.decode_rms[layer_idx].append(rms[:, -1])

    return hook


def _forward_chunk(
    *,
    model: Any,
    chunk: Sequence[_PreparedProbe],
    pad_token_id: int,
    device: Any,
    gen_kwargs: dict[str, Any],
    buffers: _HookBuffers,
) -> tuple[int, Any, Sequence[Any]]:
    import torch

    batch_ids = [p.prompt_ids for p in chunk]
    max_len = max(len(ids) for ids in batch_ids)
    padded = [[pad_token_id] * (max_len - len(ids)) + ids for ids in batch_ids]
    attn_mask = [[0] * (max_len - len(ids)) + [1] * len(ids) for ids in batch_ids]
    input_ids_t = torch.tensor(padded, dtype=torch.long, device=device)
    attention_mask_t = torch.tensor(attn_mask, dtype=torch.long, device=device)

    buffers.reset_batch()
    buffers.capturing = True
    try:
        if int(gen_kwargs.get("max_new_tokens", 0)) > 0:
            gen_out = model.generate(
                input_ids=input_ids_t,
                attention_mask=attention_mask_t,
                **gen_kwargs,
            )
            return max_len, gen_out.sequences.detach().cpu(), gen_out.scores or ()
        _ = model(
            input_ids=input_ids_t,
            attention_mask=attention_mask_t,
            use_cache=False,
        )
        return max_len, input_ids_t.detach().cpu(), ()
    finally:
        buffers.capturing = False


def _run_hooked_forwards(
    *,
    model: Any,
    tokenizer: Any,
    all_layer_modules: Sequence[Any],
    selected_layers: list[int],
    probes: Sequence[_PreparedProbe],
    gen_kwargs: dict[str, Any],
    batch_size: int,
    pad_token_id: int,
    eos_ids: set[int],
) -> tuple[list[_ProbeTrace], dict[int, np.ndarray]]:
    """Run micro-batched inference with in-hook fp16 reduction and guaranteed cleanup."""
    import torch

    device = _infer_input_device(model)
    was_training = bool(getattr(model, "training", False))
    orig_padding_side = getattr(tokenizer, "padding_side", None)
    handles: list[Any] = []
    buffers = _HookBuffers.for_layers(selected_layers)
    pooled_by_layer: dict[int, list[np.ndarray]] = {
        layer_idx: [] for layer_idx in selected_layers
    }

    traces: list[_ProbeTrace] = []
    try:
        if hasattr(model, "eval"):
            model.eval()
        if orig_padding_side is not None:
            tokenizer.padding_side = "left"

        for layer_idx in selected_layers:
            handles.append(
                all_layer_modules[layer_idx].register_forward_hook(
                    _make_capture_hook(buffers, layer_idx)
                )
            )

        with torch.inference_mode():
            for start in range(0, len(probes), batch_size):
                chunk = probes[start : start + batch_size]
                max_len, sequences, scores = _forward_chunk(
                    model=model,
                    chunk=chunk,
                    pad_token_id=pad_token_id,
                    device=device,
                    gen_kwargs=gen_kwargs,
                    buffers=buffers,
                )
                for layer_idx in selected_layers:
                    pooled_arr = buffers.pooled[layer_idx]
                    if pooled_arr is not None:
                        pooled_by_layer[layer_idx].append(pooled_arr)

                step_logprobs, step_entropies = _compute_step_logprobs_and_entropies(
                    scores, sequences, batch_len=len(chunk), max_len=max_len
                )
                traces.extend(
                    _build_batch_traces(
                        probes_chunk=chunk,
                        max_len=max_len,
                        sequences=sequences,
                        num_gen_steps=len(scores),
                        step_logprobs=step_logprobs,
                        step_entropies=step_entropies,
                        selected_layers=selected_layers,
                        batch_prefill_rms=buffers.prefill_rms,
                        batch_decode_rms=buffers.decode_rms,
                        tokenizer=tokenizer,
                        eos_ids=eos_ids,
                    )
                )
    finally:
        for handle in handles:
            handle.remove()
        if orig_padding_side is not None:
            tokenizer.padding_side = orig_padding_side
        if hasattr(model, "train"):
            model.train(was_training)

    pooled_mats = {
        layer_idx: np.concatenate(chunks, axis=0)
        for layer_idx, chunks in pooled_by_layer.items()
        if chunks
    }
    return traces, pooled_mats


def capture(
    model: Any,
    tokenizer: Any,
    probes: ProbeSet | str | Path,
    step: int,
    *,
    run: Any | None = None,
    target_run: str | None = None,
    layers: Sequence[int] | None = None,
    batch_size: int = 1,
    generate_kwargs: Mapping[str, Any] | None = None,
    chat_template_kwargs: Mapping[str, Any] | None = None,
    label: str | None = None,
    aliases: Sequence[str] | None = None,
    metadata: Mapping[str, Any] | None = None,
    plan: CapturePlan | None = None,
    wait: bool = True,
) -> PublishResult | None:
    """Capture activations for one checkpoint over a fixed ProbeSet and log an Artifact.

    Preserves caller-initialized ``model`` and ``tokenizer`` verbatim, runs under
    ``torch.inference_mode()``, reduces activations inside forward hooks to avoid GPU
    OOM, streams Parquet files to a disk-backed staging directory, and logs a single
    ``type="activation_capture"`` W&B Artifact (supporting both online and offline runs).
    """
    if step < 0:
        raise ValueError("step must be >= 0")
    if batch_size < 1:
        raise ValueError("batch_size must be >= 1")

    if run is None:
        import wandb

        run = wandb.run
        if run is None:
            raise RuntimeError(
                "No active wandb.run; call wandb.init() or pass run= explicitly"
            )

    if bool(getattr(run, "disabled", False)):
        return None

    probe_set = _resolve_probes(probes, run=run)
    all_layer_modules = _resolve_transformer_layers(model)
    num_total_layers = len(all_layer_modules)
    selected_layers = (
        list(range(num_total_layers)) if layers is None else [int(i) for i in layers]
    )
    if not selected_layers or any(
        not 0 <= i < num_total_layers for i in selected_layers
    ):
        raise ValueError(f"layers must be valid indices in [0, {num_total_layers})")

    gen_kwargs = _validate_generate_kwargs(generate_kwargs)
    model_id, model_revision = _infer_model_identity(model)
    run_id = str(getattr(run, "id", "") or getattr(run, "name", "") or "local-run")
    resolved_target_run = target_run or str(getattr(run, "path", "") or run_id)

    prepared_probes = [
        _prepare_probe(idx, row, tokenizer, chat_template_kwargs)
        for idx, row in enumerate(probe_set)
    ]
    eos_ids, pad_token_id = _resolve_eos_and_pad_ids(tokenizer, model)
    gen_kwargs.setdefault("pad_token_id", pad_token_id)

    traces, pooled_mats = _run_hooked_forwards(
        model=model,
        tokenizer=tokenizer,
        all_layer_modules=all_layer_modules,
        selected_layers=selected_layers,
        probes=prepared_probes,
        gen_kwargs=gen_kwargs,
        batch_size=batch_size,
        pad_token_id=pad_token_id,
        eos_ids=eos_ids,
    )

    run_state = _get_run_state(run)
    alignment_digest = compute_alignment_digest(_DEFAULT_CAPTURE_SITE, prepared_probes)
    layer_drift = _compute_adjacent_cka_drift(
        state_store=run_state.pooled_state,
        state_key=(resolved_target_run, alignment_digest),
        step=step,
        selected_layers=selected_layers,
        pooled_mats=pooled_mats,
    )
    prior_bytes = run_state.published_bytes.get(resolved_target_run, 0)

    with stage_checkpoint(
        run_id=run_id,
        target_run=resolved_target_run,
        step=step,
        model_id=model_id,
        model_revision=model_revision,
        layers=selected_layers,
        capture_site=_DEFAULT_CAPTURE_SITE,
        probes=prepared_probes,
        traces=traces,
        alignment_digest=alignment_digest,
        layer_drift=layer_drift,
        label=label,
        metadata=metadata,
        plan=plan,
        prior_run_bytes=prior_bytes,
        stage_dir=_resolve_stage_dir(run),
    ) as stage:
        if stage is None:
            return None
        result = publish_stage(
            run=run,
            stage=stage,
            aliases=aliases,
            metadata=metadata,
            wait=wait,
        )
        run_state.published_bytes[resolved_target_run] = prior_bytes + stage.total_bytes
        return result
