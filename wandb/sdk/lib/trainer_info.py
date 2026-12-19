"""Describe the Transformers trainer that started a run.

Transformers' `WandbCallback` calls `Run._label(code="transformers_trainer")`
while the trainer's own methods are still on the call stack. At that point we
walk up the stack to the frame whose `self` is a `transformers.Trainer` and
record the trainer's class chain: each class's name, the top-level package it
comes from, and that package's version.

The SDK records only these facts. It doesn't decide what kind of training a
class means (for example, that TRL's `GRPOTrainer` is GRPO); the W&B App
keeps that mapping, so it can change without an SDK release and apply to runs
that were already logged.

Everything here reads library internals (the frame layout, class metadata),
so any failure returns None and nothing is recorded.
"""

from __future__ import annotations

import sys
from typing import Any

_MAX_STACK_DEPTH = 50
_MAX_CLASSES = 20


def find_trainer_on_stack(max_depth: int = _MAX_STACK_DEPTH) -> Any | None:
    """Return the nearest `transformers.Trainer` instance on the call stack.

    Only looks if `transformers` is already imported; never imports it.
    """
    transformers = sys.modules.get("transformers")
    trainer_cls = getattr(transformers, "Trainer", None)
    if not isinstance(trainer_cls, type):
        return None

    frame = sys._getframe(1)
    try:
        for _ in range(max_depth):
            if frame is None:
                return None
            candidate = frame.f_locals.get("self")
            if isinstance(candidate, trainer_cls):
                return candidate
            frame = frame.f_back
        return None
    finally:
        # Frames reference their locals; drop ours to avoid a reference cycle.
        del frame


def _package(cls: type) -> str:
    return (getattr(cls, "__module__", "") or "").split(".", 1)[0]


def describe_trainer(trainer: Any) -> dict[str, Any]:
    """The trainer's class chain, most specific first, with package versions.

    For a user subclass of TRL's GRPOTrainer:

        {
            "classes": ["MyTrainer", "GRPOTrainer", "_BaseTrainer", "Trainer"],
            "modules": ["my_project", "trl", "trl", "transformers"],
            "versions": {"trl": "1.19.0", "transformers": "5.24.1"},
        }

    `modules[i]` is the top-level package that defines `classes[i]`.
    """
    chain = [cls for cls in type(trainer).__mro__ if cls is not object]
    chain = chain[:_MAX_CLASSES]
    modules = [_package(cls) for cls in chain]

    versions: dict[str, str] = {}
    for package in dict.fromkeys(modules):
        version = getattr(sys.modules.get(package), "__version__", None)
        if isinstance(version, str):
            versions[package] = version

    return {
        "classes": [cls.__name__ for cls in chain],
        "modules": modules,
        "versions": versions,
    }


def describe_trainer_on_stack() -> dict[str, Any] | None:
    """Describe the trainer on the call stack; None if none or on any error."""
    try:
        trainer = find_trainer_on_stack()
        if trainer is None:
            return None
        return describe_trainer(trainer)
    except Exception:
        return None
