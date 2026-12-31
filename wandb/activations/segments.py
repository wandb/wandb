from __future__ import annotations

from collections.abc import Mapping, Sequence
from dataclasses import dataclass
from typing import Any

from .probes import Message


@dataclass(frozen=True)
class Segment:
    """A named [start, end) interval in input token positions."""

    name: str
    start: int
    end: int


def tokenize_chat_messages(
    messages: Sequence[Message],
    tokenizer: Any,
    *,
    chat_template_kwargs: Mapping[str, Any] | None = None,
) -> tuple[list[int], list[str], list[Segment]]:
    """Tokenize chat messages and return (token_ids, tokens, role segments).

    Forwards optional ``chat_template_kwargs`` (such as ``enable_thinking=False``)
    while enforcing ``tokenize=True``, ``return_dict=False``, and
    ``add_generation_prompt=False`` so prefix boundaries stay aligned.
    """
    extra = dict(chat_template_kwargs or {})
    for reserved in ("tokenize", "return_dict", "add_generation_prompt"):
        extra.pop(reserved, None)

    segments: list[Segment] = []
    ids: list[int] = []
    for i, msg in enumerate(messages):
        prefix = list(
            tokenizer.apply_chat_template(
                messages[: i + 1],
                tokenize=True,
                return_dict=False,
                add_generation_prompt=False,
                **extra,
            )
        )
        start = len(ids)
        if prefix[:start] != ids:
            raise ValueError(
                "Chat template rewrites earlier tokens. Supply explicit segment ranges."
            )
        if len(prefix) > start:
            role_name = msg["role"].strip() or "all"
            segments.append(Segment(role_name, start, len(prefix)))
        ids = prefix
    return ids, list(tokenizer.convert_ids_to_tokens(ids)), segments
