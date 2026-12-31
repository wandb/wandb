"""Unit tests for chat segmentation and chat_template_kwargs forwarding."""

from __future__ import annotations

from typing import Any

import pytest
from wandb.activations.probes import Message
from wandb.activations.segments import Segment, tokenize_chat_messages


class _StubChatTokenizer:
    def __init__(self, *, rewrite_first: bool = False) -> None:
        self.rewrite_first = rewrite_first
        self.seen_kwargs: list[dict[str, Any]] = []
        self._vocab: dict[str, int] = {}
        self._id_to_tok: dict[int, str] = {}

    def _encode_tokens(self, tokens: list[str]) -> list[int]:
        ids: list[int] = []
        for tok in tokens:
            if tok not in self._vocab:
                idx = len(self._vocab) + 1
                self._vocab[tok] = idx
                self._id_to_tok[idx] = tok
            ids.append(self._vocab[tok])
        return ids

    def apply_chat_template(
        self,
        messages: list[dict[str, str]],
        *,
        tokenize: bool = True,
        add_generation_prompt: bool = False,
        **kwargs: Any,
    ) -> list[int]:
        self.seen_kwargs.append(dict(kwargs))
        tokens: list[str] = []
        for i, msg in enumerate(messages):
            role = msg["role"]
            content = msg["content"]
            if self.rewrite_first and i == 0 and len(messages) > 1:
                tokens.append("<REWRITTEN>")
            tokens.append(f"<{role}>")
            tokens.extend(content.split())
            if kwargs.get("enable_thinking") is False:
                tokens.append("<no_think>")
            tokens.append(f"</{role}>")
        if add_generation_prompt:
            tokens.append("<assistant>")
        return self._encode_tokens(tokens)

    def convert_ids_to_tokens(self, ids: list[int]) -> list[str]:
        return [self._id_to_tok[i] for i in ids]


def test_tokenize_chat_messages_forwards_chat_template_kwargs() -> None:
    tok = _StubChatTokenizer()
    msgs = [
        Message(role="system", content="be brief"),
        Message(role="user", content="explain cka"),
    ]
    ids, tokens, segments = tokenize_chat_messages(
        msgs,
        tok,
        chat_template_kwargs={"enable_thinking": False},
    )
    assert len(ids) == len(tokens)
    assert segments == [
        Segment("system", 0, 5),
        Segment("user", 5, 10),
    ]
    assert tok.seen_kwargs == [
        {"return_dict": False, "enable_thinking": False},
        {"return_dict": False, "enable_thinking": False},
    ]
    assert "<no_think>" in tokens


def test_tokenize_chat_messages_detects_template_rewrite() -> None:
    tok = _StubChatTokenizer(rewrite_first=True)
    msgs = [
        Message(role="system", content="hi"),
        Message(role="user", content="yo"),
    ]
    with pytest.raises(ValueError, match="rewrites earlier tokens"):
        tokenize_chat_messages(msgs, tok)


def test_tokenize_chat_messages_normalizes_empty_role_and_allows_custom_and_all() -> (
    None
):
    tok = _StubChatTokenizer()
    msgs = [
        Message(role="developer", content="rule"),
        Message(role="", content="plain"),
        Message(role="all", content="everything"),
    ]
    _, _, segments = tokenize_chat_messages(msgs, tok)
    assert [s.name for s in segments] == ["developer", "all", "all"]
