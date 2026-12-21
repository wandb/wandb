from __future__ import annotations

import pytest
from wandb.sdk.lib import urls

_TEST_CASES: tuple[tuple[str, bool], ...] = (
    ("https://api.wandb.ai", True),
    ("http://123.123.123.123", True),
    ("https://", False),
    ("https://wandb.ai\t", False),
    ("https://wandb.ai\r", False),
    ("https://wandb.ai\n", False),
    ("file://wandb.ai", False),
    ("https://wandb.ai\x00", False),
)


@pytest.mark.parametrize("url, is_valid", _TEST_CASES)
def test_validate_url(url: str, is_valid: bool):
    if is_valid:
        urls.validate_url(url)
    else:
        with pytest.raises(ValueError):
            urls.validate_url(url)


def test_validate_url_requires_string():
    with pytest.raises(TypeError, match="Expected a string"):
        urls.validate_url(123)


@pytest.mark.parametrize(
    "url",
    [
        "https://forge.coreweave.com",
        "https://forge.coreweave.com/wandb",
        "http://forge.coreweave.com/api/wandb",
        "https://forge.coreweave.com:443/api/wandb",
        "http://api.forge.coreweave.com",
    ],
)
def test_normalize_forge_base_url_rejects_other_forge_urls(url: str):
    with pytest.raises(ValueError, match=urls.DEFAULT_BASE_URL):
        urls.normalize_forge_base_url(url)


def test_normalize_forge_base_url():
    assert (
        urls.normalize_forge_base_url("https://forge.coreweave.com/api/wandb/")
        == urls.DEFAULT_BASE_URL
    )


@pytest.mark.parametrize(
    "api_url, ces_url",
    [
        ("https://api.wandb.ai", "https://evaluations.wandb.ai"),
        ("https://api.forge.coreweave.com", "https://evaluations.wandb.ai"),
        ("https://api.qa.wandb.ai", "https://evaluations.qa.wandb.ai"),
        ("https://api.qa.forge.coreweave.com", "https://evaluations.qa.wandb.ai"),
        ("https://wandb.example.com", "https://wandb.example.com/evaluations"),
        ("https://example.com/wandb/", "https://example.com/wandb/evaluations"),
    ],
)
def test_api_to_ces_url(api_url: str, ces_url: str):
    assert urls.api_to_ces_url(api_url) == ces_url
