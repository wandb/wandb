"""Authenticated JSON POSTs without the SDK, proxies, or redirect handling."""

import asyncio
import base64
import http.client
import json
import secrets
import time
import uuid
from contextlib import closing
from urllib.parse import urlsplit


def _client_id() -> str:
    # UUIDv7 for Python 3.12. The two fixed fields are the version and variant.
    stamp = time.time_ns() // 1_000_000
    high = (stamp << 16) | (7 << 12) | secrets.randbits(12)
    low = (2 << 62) | secrets.randbits(62)
    return str(uuid.UUID(int=(high << 64) | low))


class Transport:
    def __init__(self, base_url: str, key: str, *, shared: bool = False):
        if not key or not key.strip():
            raise ValueError("An API key is required")
        url = urlsplit(base_url)
        if not url.hostname or url.username is not None or url.query or url.fragment:
            raise ValueError("Invalid API base URL")
        loopback = url.hostname in {"localhost", "127.0.0.1", "::1"}
        if url.scheme != "https" and not (loopback and url.scheme == "http"):
            raise ValueError("HTTPS is required outside localhost")
        secure = url.scheme == "https"
        self._client = (
            http.client.HTTPSConnection if secure else http.client.HTTPConnection
        )
        self._host = url.hostname
        self._port = url.port or (443 if secure else 80)
        self._prefix = url.path.rstrip("/")
        self._auth = "Basic " + base64.b64encode(f"api:{key}".encode()).decode()
        self._shared_id = _client_id() if shared else None

    async def post(self, path: str, payload: dict) -> dict:
        """Return the complete response. Never include response text in errors."""
        if not path.startswith("/") or path.startswith("//"):
            raise ValueError("Expected an absolute path on the API origin")
        try:
            async with asyncio.timeout(20):
                result = await asyncio.to_thread(self._post, path, payload)
        except (OSError, http.client.HTTPException, ValueError, RecursionError):
            raise RuntimeError("W&B request failed or returned invalid JSON") from None
        if isinstance(result, dict):
            if path == "/graphql" and (
                result.get("errors") or not isinstance(result.get("data"), dict)
            ):
                raise RuntimeError("GraphQL request failed")
            return result
        raise RuntimeError("Expected a JSON object")

    def _post(self, path: str, payload: dict) -> dict:
        headers = {"Content-Type": "application/json", "Authorization": self._auth}
        if self._shared_id:
            headers["X-WANDB-USE-ASYNC-FILESTREAM"] = "true"
            field = (
                "X-WANDB-CLIENT-ID" if path == "/graphql" else "X-WANDB-ASYNC-CLIENT-ID"
            )
            headers[field] = self._shared_id
        body = json.dumps(payload, allow_nan=False).encode()
        with closing(self._client(self._host, self._port, timeout=15)) as conn:
            conn.request("POST", self._prefix + path, body, headers)
            response = conn.getresponse()
            if not 200 <= response.status < 300:
                raise RuntimeError(f"W&B request failed with HTTP {response.status}")
            return json.loads(response.read())
