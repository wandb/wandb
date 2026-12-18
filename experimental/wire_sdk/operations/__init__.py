"""Exact GraphQL request templates. Loading and dispatch use the standard library."""

import json
from functools import cache
from importlib.resources import files


@cache
def _catalog():
    return json.loads(files(__package__).joinpath("catalog.json").read_bytes())


def selectors(name: str | None = None) -> list[str]:
    """List exact selectors, optionally restricted to one operation name."""
    return [
        k
        for k in _catalog()["operations"]
        if name is None or k.partition("@")[0] == name
    ]


def _entry(selector):
    try:
        return _catalog()["operations"][selector]
    except KeyError:
        choices = selectors(selector)
        if choices:
            raise ValueError(f"Ambiguous operation. Choose one of {choices}") from None
        raise ValueError(f"Unknown operation {selector!r}") from None


def signature(selector: str) -> dict[str, str]:
    """Declared variable types and optional GraphQL defaults."""
    return _entry(selector)[0].copy()


def payload(selector: str, variables: dict) -> dict:
    """Build a JSON request body. Values are already encoded GraphQL variables."""
    types, query, *refs = _entry(selector)
    if not isinstance(variables, dict):
        raise TypeError("Expected a JSON object for variables")
    if extra := variables.keys() - types.keys():
        raise ValueError(f"Undeclared variables: {sorted(extra)}")
    for key, spec in types.items():
        if (
            spec.partition("=")[0].endswith("!")
            and variables.get(key) is None
            and (key in variables or "=" not in spec)
        ):
            raise ValueError(f"Missing or null required variable {key}")
    query += "".join(_catalog()["fragments"][idx] for idx in refs)
    return {
        "operationName": selector.partition("@")[0],
        "query": query,
        "variables": variables.copy(),
    }
