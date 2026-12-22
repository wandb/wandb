"""Static SDK source inventory. Never import or evaluate the scanned code."""

import ast
import re
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
SKIP = re.compile(
    r"/(?:vendor|tests?|testdata|gqlmock|monitor|symon|system_monitor|[^/]+test)/|(?:_test\.go|_pb2\.py)$|/test_[^/]+\.py$"
)
OP = re.compile(r"\s*(?:#graphql\s*)?(?:query|mutation|subscription)\s+(\w+)\s*[(\{]")
GO_STRING = re.compile(r"\x60([^\x60]*)\x60")


def sources():
    names = subprocess.check_output(
        ["git", "ls-files", "--", "core", "wandb", "tools/graphql_codegen"],
        cwd=ROOT,
        text=True,
    )
    for name in names.splitlines():
        if not SKIP.search(name) and name.endswith((".py", ".go", ".graphql")):
            yield name, (ROOT / name).read_text(encoding="utf-8")


def _template(node):
    # Recognize bare variables and the fixed ", ".join(list) form as data.
    parts = []
    for piece in node.values:
        match piece:
            case ast.Constant(value=str(text)):
                parts.append(text)
            case ast.FormattedValue(
                value=ast.Name(id=key), conversion=-1, format_spec=None
            ):
                parts.append((key,))
            case ast.FormattedValue(
                value=ast.Call(
                    func=ast.Attribute(value=ast.Constant(value=", "), attr="join"),
                    args=[ast.Name(id=key)],
                ),
                conversion=-1,
                format_spec=None,
            ):
                parts.append((key,))
            case _:
                return []
    return parts


def _literal(expr):
    match expr:
        case ast.Constant(value=str(text)):
            return text
        case ast.List(elts=items):
            return ", ".join(_literal(v) for v in items)
    raise ValueError("Expected literal string or list")


def _pieces(block):
    """Collect the paired declarations and arguments in launch and artifact code."""
    fields = {"mutation_params", "mutation_input", "query_vars", "query_args"}
    result = {}
    for stmt in block:
        match stmt:
            case ast.Assign(targets=[ast.Name(id=k)], value=v) if k in fields:
                result[k] = _literal(v)
            case ast.AugAssign(target=ast.Name(id=k), op=ast.Add(), value=v) if (
                k in fields
            ):
                result[k] = (", " if isinstance(v, ast.List) else "") + _literal(v)
            case ast.Expr(
                value=ast.Call(
                    func=ast.Attribute(value=ast.Name(id=k), attr="append"), args=[v]
                )
            ) if k in fields:
                result[k] = ", " + _literal(v)
    return result


def _environments(block):
    envs = [_pieces(block)]
    for stmt in block:
        if isinstance(stmt, ast.If) and (parts := _pieces(stmt.body)):
            envs += [env | {k: env[k] + v for k, v in parts.items()} for env in envs]
    return envs


def _replace(expr, literals):
    match expr:
        case ast.Name(id=key):
            return literals[key]
        case ast.Call(func=ast.Attribute(value=base, attr="replace"), args=[a, b]):
            return _replace(base, literals).replace(
                _replace(a, literals), _replace(b, literals)
            )
    return _literal(expr)


def _sweeps(block):
    literals, queries = {}, []
    for stmt in block:
        match stmt:
            case ast.Assign(targets=[ast.Name(id=key)], value=expr):
                if key in {"mutation_str", "project_query"}:
                    literals[key] = _literal(expr)
                elif re.fullmatch(r"mutation_\d+", key):
                    queries.append(_replace(expr, literals))
    return queries


def _expand(node, name, constants, block):
    parts = _template(node)
    if name in {"Run", "Runs"}:
        envs = [
            dict(fragment=constants[k], fragment_name=constants[k + "_NAME"])
            for k in ("RUN_FRAGMENT", "LIGHTWEIGHT_RUN_FRAGMENT")
        ]
    elif name == "RunFiles":
        envs = [constants]
    elif name in {
        "UseArtifact",
        "pushToRunQueueByName",
        "pushToRunQueue",
        "createLaunchAgent",
    }:
        envs = _environments(block)
    else:
        return []
    return [
        "".join(p if isinstance(p, str) else env[p[0]] for p in parts)
        for env in envs
        if parts
    ]


def _variants(node, name, constants, tree):
    # Expand only known, finite source templates. No execution of the SDK.
    if isinstance(node, ast.JoinedStr) or "_PROJECT_QUERY_" in node.value:
        blocks = (
            f.body
            for f in ast.walk(tree)
            if isinstance(f, (ast.FunctionDef, ast.AsyncFunctionDef))
            and f.lineno <= node.lineno <= f.end_lineno
        )
        block = next(blocks, tree.body)
        if name == "UpsertSweep":
            return _sweeps(block)
        return _expand(node, name, constants, block)
    text = node.value
    if "{{" not in text:
        return [text]
    choices = {
        "UpsertBucket": [(constants.get("RUN_FRAGMENT"),)],
        "RunFullHistory": [("history",), ("events",)],
        "DeleteRun": [
            ("", ""),
            ("$deleteArtifacts: Boolean", "deleteArtifacts: $deleteArtifacts"),
        ],
    }
    return [
        text.replace("{{", "{")
        .replace("}}", "}")
        .replace("{}", args[0], 1)
        .replace("{}", args[-1], 1)
        for args in choices.get(name, [])
    ]


def _python(text):
    tree = ast.parse(text)
    constants = {
        n.targets[0].id: n.value.value
        for n in tree.body
        if isinstance(n, ast.Assign)
        and isinstance(n.targets[0], ast.Name)
        and isinstance(n.value, ast.Constant)
        and isinstance(n.value.value, str)
    }
    # Visit the whole f-string once, never its incomplete literal pieces.
    pieces = {
        v for n in ast.walk(tree) if isinstance(n, ast.JoinedStr) for v in n.values
    }
    for node in ast.walk(tree):
        if node in pieces or not isinstance(node, (ast.JoinedStr, ast.Constant)):
            continue
        first = node.values[0] if isinstance(node, ast.JoinedStr) else node
        value = getattr(first, "value", None)
        if isinstance(value, str) and (m := OP.match(value)):
            yield node.lineno, m[1], _variants(node, m[1], constants, tree)


def candidates(path, text):
    if not OP.search(text):
        return
    if path.endswith(".py"):
        yield from _python(text)
    else:
        for match in GO_STRING.finditer(text):
            if m := OP.match(match[1]):
                yield text.count("\n", 0, match.start()) + 1, m[1], [match[1]]
