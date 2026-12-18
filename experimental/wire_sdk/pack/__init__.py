"""Lossless line and lexical-template grammars. Decoding only returns bytes."""

import json
import keyword
import re
import zlib
from collections import Counter

# Skip comments and multiline strings. The two languages share the slot syntax.
_SLOT = (
    rb"""(?P<slot>"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'|[a-zA-Z_]\w*|\d+(?:\.\d+)?)"""
)
_PY = re.compile(rb'(?s:""".*?"""|\'\'\'.*?\'\'\')|#[^\n]*|' + _SLOT)
_GO = re.compile(rb"(?s:/\*.*?\*/|`[^`]*`)|//[^\n]*|" + _SLOT)
_PY_KEYS = {s.encode() for s in keyword.kwlist} | {b"self", b"cls"}
_GO_KEYS = set(
    b"break default func interface select case defer go map struct chan else goto package "
    b"switch const fallthrough if range type continue for import return var".split()
)


def _templates(path, data):
    pattern, keywords = (_PY, _PY_KEYS) if path.endswith(".py") else (_GO, _GO_KEYS)
    args = []

    def slot(match):
        token = match["slot"]
        if not token or token in keywords or b"\n" in token or b"\r" in token:
            return match[0]
        args.append(token)
        return b"\x01"

    skeleton = pattern.sub(slot, data)
    offset = 0
    for shape in skeleton.splitlines(keepends=True):
        end = offset + shape.count(b"\x01")
        yield shape, args[offset:end]
        offset = end


def _intern(items):
    """A zero introduces a value. Positive unsigned varints reuse a one-based ID."""
    table = {}
    codes = bytearray()
    for item in items:
        index = table.get(item, 0)
        if not index:
            table[item] = len(table) + 1
        while index >= 128:
            codes.append(128 | (index & 127))
            index >>= 7
        codes.append(index)
    return list(table), bytes(codes)


def _expand(codes, entries):
    seen = []
    index = shift = 0
    for byte in codes:
        index |= (byte & 127) << shift
        if byte >= 128:
            shift += 7
            continue
        if not index:
            seen.append(next(entries))
        yield seen[index - 1]
        index = shift = 0


def _join(shape, args):
    first, *parts = shape.split(b"\x01")
    return first + b"".join(next(args) + part for part in parts)


def _grammar(files):
    # Expand each distinct line once, regardless of how many files contain it.
    rules = {}
    for path, data in files.items():
        lines = data.splitlines(keepends=True)
        for line, pair in zip(lines, _templates(path, data), strict=True):
            rules.setdefault(line, pair)
    shapes, calls = _intern(s for s, _ in rules.values())
    words, params = _intern(w for _, args in rules.values() for w in args)
    counts = Counter(s for s, args in rules.values() if args)
    stats = {
        "distinct_shapes": len(shapes),
        "argument_occurrences": sum(len(args) for _, args in rules.values()),
        "distinct_arguments": len(words),
        "templates_used_by_multiple_distinct_lines": sum(
            n > 1 for n in counts.values()
        ),
        "distinct_lines_using_those_templates": sum(
            n for n in counts.values() if n > 1
        ),
    }
    return [calls, b"\0".join(shapes), params, b"\0".join(words)], stats


def encode(files, *, templates):
    """Build a portable archive from an ordered mapping of paths to source bytes."""
    if any(b"\0" in data or b"\x01" in data for data in files.values()):
        raise ValueError("Reserved byte in source")
    lines = [line for data in files.values() for line in data.splitlines(keepends=True)]
    unique, references = _intern(lines)
    stats = {
        "lines": len(lines),
        "distinct_lines": len(unique),
        "duplicate_lines": len(lines) - len(unique),
    }
    if templates:
        body, extra = _grammar(files)
        stats.update(extra)
    else:
        body = [b"\0".join(unique)]
    parts = [references, *body]
    paths = [(path, len(data)) for path, data in files.items()]
    header = json.dumps([paths, list(map(len, parts))], separators=(",", ":")).encode()
    raw = header + b"\n" + b"".join(parts)
    blob = b"WPK1" + zlib.compress(raw, 9)
    return blob, dict(stats, grammar_bytes=len(raw), archive_bytes=len(blob))


def decode(blob):
    """Recover every file in memory without importing or executing source."""
    if not blob.startswith(b"WPK1"):
        raise ValueError("Unknown archive format")
    header, data = zlib.decompress(blob[4:]).split(b"\n", 1)
    paths, sizes = json.loads(header)
    if len(sizes) not in (2, 5) or sum(sizes) != len(data):
        raise ValueError("Invalid grammar sections")
    parts = []
    start = 0
    for n in sizes:
        parts.append(data[start : start + n])
        start += n
    if len(parts) == 2:
        entries = iter(parts[1].split(b"\0"))
    else:
        _, calls, shapes, params, words = parts
        args = _expand(params, iter(words.split(b"\0")))
        entries = (_join(s, args) for s in _expand(calls, iter(shapes.split(b"\0"))))
    source = b"".join(_expand(parts[0], entries))
    files = {}
    offset = 0
    for name, n in paths:
        files[name] = source[offset : offset + n]
        offset += n
    if offset != len(source):
        raise ValueError("Invalid file sizes")
    return files
