"""Selectors for the system metrics a run records."""

import re
from typing import get_args

from wandb.sdk.lib._system_metrics_generated import (
    MetricName,
    MetricPath,
    MetricSelector,
)

__all__ = ["MetricSelector", "matching_metrics"]


def matching_metrics(pattern: str) -> tuple[MetricSelector, ...]:
    r"""Return measurement paths and OpenTelemetry names that fully match a regex.

    For example, pass `matching_metrics(r"com\.nvidia\.gpu\..*\.clock")` to
    `x_stats_keep` to record NVIDIA memory and SM clocks. The regex runs against
    the SDK's catalog, so a match does not imply the device reports that metric.

    Raises:
        re.error: If the pattern is invalid.
        ValueError: If no measurement matches.
    """
    regex = re.compile(pattern)
    matches = tuple(
        key
        for alias in (MetricPath, MetricName)
        for key in get_args(alias)
        if regex.fullmatch(key)
    )
    if not matches:
        raise ValueError(f"No system metric matches {pattern!r}")
    return matches
