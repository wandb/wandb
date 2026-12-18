"""Build-time GraphQL dependency checks and lossless factoring of shared fragments."""

import gzip
import hashlib
import json
import re
from collections import Counter, defaultdict
from itertools import pairwise
from pathlib import Path

import graphql as gql

from .extract import candidates, sources

HERE = Path(__file__).parent
# These rules depend only on the document. Server schema validation is separate.
RULES = (
    gql.KnownFragmentNamesRule,
    gql.NoFragmentCyclesRule,
    gql.NoUnusedFragmentsRule,
    gql.NoUndefinedVariablesRule,
    gql.NoUnusedVariablesRule,
    gql.UniqueVariableNamesRule,
    gql.UniqueFragmentNamesRule,
)
SCHEMA = gql.GraphQLSchema(
    query=gql.GraphQLObjectType("Query", {"stub": gql.GraphQLString})
)


def _signature(op):
    return {
        v.variable.name.value: gql.print_ast(v.type)
        + ("=" + gql.print_ast(v.default_value) if v.default_value is not None else "")
        for v in op.variable_definitions or ()
    }


def _definitions(text):
    doc = gql.parse(text)
    if errors := gql.validate(SCHEMA, doc, rules=RULES):
        raise ValueError([error.message for error in errors])
    op, *fragments = doc.definitions
    if not isinstance(op, gql.OperationDefinitionNode) or any(
        not isinstance(f, gql.FragmentDefinitionNode) for f in fragments
    ):
        raise ValueError("Expected one operation followed by its fragment dependencies")
    return op, fragments


def _index():
    docs, catalog = defaultdict(list), defaultdict(dict)
    counts, unsupported = Counter(), []
    for path, text in sources():
        if path.endswith(".graphql"):
            docs[Path(path).parent].append(text)
            continue
        lang = "go" if path.endswith(".go") else "py"
        kind = (
            "generated"
            if path.endswith(("_generated/operations.py", "gql_gen.go"))
            else "inline"
        )
        for line, name, variants in candidates(path, text):
            counts[f"{lang}_{kind}"] += 1
            if not variants:
                unsupported.append(f"{path}:{line} {name}")
            for raw in variants:
                catalog[name].setdefault(raw, lang)
    return docs, catalog, counts, unsupported


def _choices(catalog, lang, name):
    return [
        gql.parse(raw)
        for raw, origin in catalog.get(name, {}).items()
        if origin == lang
    ]


def _crosscheck(docs, catalog):
    """Compare source documents with emitted SDK constants. Codegen can add __typename."""
    total, exact, missing, different = 0, 0, [], []
    for directory, texts in docs.items():
        lang = "go" if directory.parts[0] == "core" else "py"
        parsed = gql.parse("\n".join(texts))
        for name, doc in gql.separate_operations(parsed).items():
            total += 1
            choices = _choices(catalog, lang, name)
            signature_match, ast_match, equivalent = _compare(doc, name, choices)
            exact += ast_match
            if not signature_match:
                missing.append(name)
            if not equivalent:
                different.append(name)
    return {
        "definitions": total,
        "identical_ast": exact,
        "missing_signatures": missing,
        "different_ignoring_typename": different,
    }


def _compare(doc, name, choices):
    def without_typename(d):
        return [re.sub(r"(?m)^ +__typename\n", "", text) for text in _canonical(d)]

    return (
        _declared(doc, name) in [_declared(d, name) for d in choices],
        _canonical(doc) in [_canonical(d) for d in choices],
        without_typename(doc) in [without_typename(d) for d in choices],
    )


def _declared(doc, name):
    op = gql.get_operation_ast(doc, name)
    return op.operation, _signature(op)


def _canonical(doc):
    return sorted(gql.print_ast(node) for node in doc.definitions)


def _entry(name, raw, fragments):
    op, pieces = _definitions(raw)
    if op.name.value != name:
        raise ValueError(f"Mismatched operation {name}")
    # Preserve whitespace and exact generated query text.
    offsets = [0, *(f.loc.start for f in pieces), len(raw)]
    chunks = [raw[i:j] for i, j in pairwise(offsets)]
    refs = [fragments.setdefault(part, len(fragments)) for part in chunks[1:]]
    return [_signature(op), chunks[0], *refs]


def _pack(catalog):
    fragments, operations = {}, {}
    for name, variants in sorted(catalog.items()):
        counts = Counter(variants.values())
        for raw, lang in sorted(variants.items()):
            key = name if len(variants) == 1 else f"{name}@{lang}"
            if counts[lang] > 1:
                key += "-" + hashlib.sha256(raw.encode()).hexdigest()[:8]
            if key in operations:
                raise ValueError(f"Selector collision {key}")
            operations[key] = _entry(name, raw, fragments)
    return {"fragments": list(fragments), "operations": operations}


def build(write=False):
    docs, queries, counts, unsupported = _index()
    packed = _pack(queries)
    data = (json.dumps(packed, indent=0, separators=(",", ":")) + "\n").encode()
    source_stats = _crosscheck(docs, queries)
    if write:
        (HERE / "catalog.json").write_bytes(data)
    elif (HERE / "catalog.json").read_bytes() != data:
        raise ValueError("Catalog is stale. Rebuild it with the build command.")
    raw = b"".join(t.encode() for group in queries.values() for t in group)
    runtime = (HERE / "__init__.py").read_bytes()
    return {
        "source_sites": counts,
        "unsupported": unsupported,
        "graphql_sources": source_stats,
        "selectors": len(packed["operations"]),
        "names": len(queries),
        "ambiguous": {k: len(v) for k, v in sorted(queries.items()) if len(v) > 1},
        "fragments": len(packed["fragments"]),
        "fragment_references": sum(len(v) - 2 for v in packed["operations"].values()),
        "query_bytes": len(raw),
        "query_gzip": len(gzip.compress(raw, mtime=0)),
        "catalog_bytes": len(data),
        "catalog_gzip": len(gzip.compress(data, mtime=0)),
        "runtime_bytes": len(runtime),
        "runtime_gzip": len(gzip.compress(runtime, mtime=0)),
    }
