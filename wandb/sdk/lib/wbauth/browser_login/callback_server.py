from __future__ import annotations

import http.server
import secrets
import socketserver
import time
import urllib.parse
from collections.abc import Callable
from typing import Any, cast

from typing_extensions import override

from ..host_url import HostUrl
from .credentials import TokenSet

_CALLBACK_PATH = "/callback"
_SUCCESS_PATH = "/cli-login-success"
_CANCELLED_PATH = "/cli-login-cancelled"


def _page_url(host: HostUrl, path: str) -> str:
    """Returns the URL of a login page, which is at the root of the host."""
    parts = urllib.parse.urlsplit(host.app_url)
    return f"{parts.scheme}://{parts.netloc}{path}"


class _CallbackHandler(http.server.BaseHTTPRequestHandler):
    """Receives the authorization server's redirect."""

    @property
    def _login_server(self) -> _CallbackServer:
        return cast("_CallbackServer", self.server)

    @override
    def setup(self) -> None:
        super().setup()

        # An idle connection, like a browser preconnect, must not stall the
        # login, and no connection may hold the server past its deadline.
        server = self._login_server
        limit = min(server.request_timeout, server.remaining())
        # A timeout of zero would make the socket non-blocking instead.
        self.connection.settimeout(max(limit, 0.001))

    def do_GET(self) -> None:
        url = urllib.parse.urlparse(self.path)
        if url.path != _CALLBACK_PATH:
            self.send_error(404)
            return

        params = urllib.parse.parse_qs(url.query)
        server = self._login_server

        # Other requests to the loopback port must not end the login.
        state = _first(params, "state") or ""
        if not secrets.compare_digest(state.encode(), server.state.encode()):
            self.send_error(400)
            return

        # Reply after the exchange so a failed login never shows the success page.
        try:
            server.result = server.exchange(params)
        except Exception as e:
            server.result = e

        location = server.success_url
        if isinstance(server.result, Exception):
            location = server.cancelled_url

        self.send_response(302)
        self.send_header("Location", location)
        # The request URL carries an authorization code.
        self.send_header("Cache-Control", "no-store")
        self.send_header("Referrer-Policy", "no-referrer")
        self.end_headers()

    @override
    def log_message(self, format: str, *args: Any) -> None:
        """Silences the default logging to stderr."""


class _CallbackServer(socketserver.TCPServer):
    """A server on an ephemeral loopback port that receives the redirect."""

    def __init__(
        self,
        host: HostUrl,
        state: str,
        exchange: Callable[[dict[str, list[str]]], TokenSet],
        *,
        request_timeout: float,
    ) -> None:
        super().__init__(("127.0.0.1", 0), _CallbackHandler)
        self.state = state
        self.exchange = exchange
        self.request_timeout = request_timeout
        port = self.server_address[1]
        self.redirect_uri = f"http://127.0.0.1:{port}{_CALLBACK_PATH}"
        self.success_url = _page_url(host, _SUCCESS_PATH)
        self.cancelled_url = _page_url(host, _CANCELLED_PATH)

        # The tokens or the error, once the redirect has been handled.
        self.result: TokenSet | Exception | None = None

        # When the login gives up; set by _wait_for_login.
        self.deadline = float("inf")

    @override
    def server_bind(self) -> None:
        # HTTPServer's version calls socket.getfqdn(), a reverse DNS lookup
        # that can take 30 s on macOS.
        socketserver.TCPServer.server_bind(self)
        self.server_name, self.server_port = self.server_address[:2]

    def remaining(self) -> float:
        """Returns the seconds left before the deadline."""
        return self.deadline - time.monotonic()


def _wait_for_login(server: _CallbackServer, *, timeout: float) -> TokenSet:
    """Blocks until a redirect with the expected state has been handled."""
    server.deadline = time.monotonic() + timeout

    while server.result is None:
        remaining = server.remaining()
        if remaining <= 0:
            raise TimeoutError(
                "Timed out waiting for the login to complete in the browser."
            )
        server.timeout = remaining
        server.handle_request()

    if isinstance(server.result, Exception):
        raise server.result
    return server.result


def _first(params: dict[str, list[str]], name: str) -> str | None:
    values = params.get(name)
    return values[0] if values else None
