"""Immediate, single-file uploads using a separate credential-free PUT."""

import asyncio
import http.client
import json
import re
from contextlib import closing
from pathlib import Path
from urllib.parse import parse_qsl, urlsplit

from ..operations import payload

_LOCAL = {"localhost", "127.0.0.1", "::1"}
_HEADER = re.compile(
    r"content-(type|md5|encoding|disposition)|cache-control|x-(amz|goog|ms)-[\w-]+",
    re.ASCII,
)


def _target(origin, raw):
    """Only accept absolute presigned HTTPS URLs or paired local test endpoints."""
    url = urlsplit(raw)
    host = url.hostname
    if not host or url.username is not None or url.fragment or "\\" in raw:
        raise ValueError("Invalid upload URL")
    local = host in _LOCAL and origin in _LOCAL
    if local and url.scheme in {"http", "https"}:
        return url
    if host in _LOCAL or origin in _LOCAL or url.scheme != "https":
        raise ValueError("Invalid upload origin")
    if not re.fullmatch(r"[a-z0-9.-]+\.[a-z]{2,}", host) or host.endswith(".localhost"):
        raise ValueError("Expected an object store hostname")
    fields = {k.lower() for k, v in parse_qsl(url.query) if v}
    if not fields.intersection(
        {"signature", "x-amz-signature", "x-goog-signature", "sig"}
    ):
        raise ValueError("Missing upload signature")
    return url


def _headers(lines):
    headers = {}
    for line in lines:
        key, sep, value = line.partition(":")
        key = key.lower()
        if not sep or not _HEADER.fullmatch(key) or "\n" in value or "\r" in value:
            raise ValueError("Invalid upload header")
        headers[key] = value.strip()
    return headers


def _put(url, headers, data):
    # Never reuse the authenticated GraphQL transport. HTTPSConnection verifies
    # certificates and hostnames by default and http.client never redirects.
    client = (
        http.client.HTTPSConnection
        if url.scheme == "https"
        else http.client.HTTPConnection
    )
    path = (url.path or "/") + ("?" + url.query if url.query else "")
    try:
        with closing(client(url.hostname, url.port, timeout=30)) as conn:
            conn.request("PUT", path, data, headers)
            status = conn.getresponse().status
    except (OSError, ValueError, http.client.HTTPException):
        raise RuntimeError("Run file upload failed") from None
    if not 200 <= status < 300:
        raise RuntimeError(f"Run file upload failed with HTTP {status}")


async def _upload(run, files):
    variables = dict(
        entity=run.entity, project=run.project, run=run.id, files=list(files)
    )
    request = payload("CreateRunFiles@go", variables)
    result = await run._http.post("/graphql", request)
    try:
        info = result["data"]["createRunFiles"]
        headers = _headers(info.get("uploadHeaders") or [])
        targets = {
            f["name"]: _target(run._http._host, f["uploadUrl"]) for f in info["files"]
        }
    except (AttributeError, KeyError, ValueError, TypeError):
        raise RuntimeError("Invalid run file upload response") from None
    if targets.keys() != files.keys() or len(targets) != len(info["files"]):
        raise RuntimeError("Expected one upload URL per file")
    for name, url in targets.items():
        await asyncio.to_thread(_put, url, headers, files[name])
    await run._http.post(f"/files/{run.path}/file_stream", {"uploaded": list(files)})


def _read(path, base_path):
    path = Path(path)
    if base_path is None:
        base_path = path.parent.parent if path.is_absolute() else Path.cwd()
    base = Path(base_path).absolute()
    relative = path.absolute().relative_to(base)
    name = relative.as_posix()
    if ".." in relative.parts or re.search(r"[\x00-\x1f\\:*?\[\]]", name):
        raise ValueError("Expected a literal path beneath base_path")
    source = base.resolve(strict=True) / relative
    if source.resolve(strict=True) != source or not source.is_file():
        raise ValueError("Expected a regular file without symlinks")
    return name, source.read_bytes()


async def save(run, path, base_path=None, policy="now"):
    """Upload one explicitly named local file, returning the run-relative name."""
    if policy != "now":
        raise ValueError("Only policy='now' is supported")
    name, contents = await asyncio.to_thread(_read, path, base_path)
    await _upload(run, {name: contents})
    return [name]


async def finish(run):
    """Upload final config and summary snapshots before FileStream completion."""
    config = {key: {"value": value} for key, value in run.config.items()}
    files = {"config.yaml": config, "wandb-summary.json": dict(run.summary)}
    await _upload(
        run,
        {
            name: json.dumps(obj, allow_nan=False).encode()
            for name, obj in files.items()
        },
    )
