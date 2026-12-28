from typing import get_args

import pytest
from wandb.sdk.lib import _system_metrics_generated as generated
from wandb.sdk.lib._system_metrics_generate import catalog
from wandb.sdk.system_metrics import MetricSelector, matching_metrics


def test_selectors_match_schema():
    aliases = catalog()
    for alias, selectors in aliases.items():
        assert set(get_args(getattr(generated, alias))) == selectors
    assert set(get_args(MetricSelector)) == set().union(*aliases.values())


def test_matching_metrics_expands_only_measurements():
    assert matching_metrics(r"host\.network.*|com\.nvidia\.gpu\..*\.clock") == (
        "host.network.recv_bytes",
        "host.network.sent_bytes",
        "host.network.tcp_retransmits",
        "com.nvidia.gpu.memory.clock",
        "com.nvidia.gpu.sm.clock",
    )


def test_matching_metrics_requires_a_full_match():
    with pytest.raises(ValueError, match="No system metric matches"):
        matching_metrics(r"host\.network")
