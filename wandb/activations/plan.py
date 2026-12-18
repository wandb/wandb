from __future__ import annotations

from dataclasses import dataclass

from wandb.errors.term import termwarn

_warned: set[tuple[str, str]] = set()

# Internal Parquet layout and registration payload defaults.
DEFAULT_TRACE_ROW_GROUP_SIZE = 1
DEFAULT_PARQUET_COMPRESSION = "zstd"
MAX_REGISTRATION_BYTES = 4 * 1024 * 1024  # 4 MiB server limit on registration.json


@dataclass(frozen=True)
class CapturePlan:
    max_capture_bytes: int = 2 * 1024 * 1024 * 1024  # 2 GiB per capture
    max_run_bytes: int = 20 * 1024 * 1024 * 1024  # 20 GiB per run


def _warn_budget(
    run_id: str, dimension: str, limit: int, observed: int, action: str
) -> None:
    key = (run_id, dimension)
    if key in _warned:
        return
    _warned.add(key)
    termwarn(
        f"Activation capture {run_id} exceeded CapturePlan.max_{dimension}={limit} "
        f"(observed {observed}, {action})."
    )
