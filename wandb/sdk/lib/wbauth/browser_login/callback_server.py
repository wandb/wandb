from __future__ import annotations

import http.server
import secrets
import socketserver
import time
import urllib.parse
from collections.abc import Callable
from typing import Any, cast

from typing_extensions import final, override

from ..host_url import HostUrl
from .credentials import TokenSet

_CALLBACK_PATH = "/callback"
_SUCCESS_PATH = "/cli-login-success"
_CANCELLED_PATH = "/cli-login-cancelled"
_REQUEST_TIMEOUT_SECONDS = 5.0


def page_url(host: HostUrl, path: str) -> str:
    """Returns the URL of a login page, which is at the root of the host."""
    parts = urllib.parse.urlsplit(host.app_url)
    return f"{parts.scheme}://{parts.netloc}{path}"


class _CallbackHandler(http.server.BaseHTTPRequestHandler):
    """Receives the authorization server's redirect."""

    @property
    def _login_server(self) -> CallbackServer:
        return cast("CallbackServer", self.server)

    @override
    def setup(self) -> None:
        super().setup()

        # An idle connection, like a browser preconnect, must not stall the
        # login, and no connection may hold the server past its deadline.
        limit = min(_REQUEST_TIMEOUT_SECONDS, self._login_server.remaining())
        # A timeout of zero would make the socket non-blocking instead.
        self.connection.settimeout(max(limit, 0.001))

    def do_GET(self) -> None:
        url = urllib.parse.urlparse(self.path)
        if url.path != _CALLBACK_PATH:
            self.send_error(404)
            return

        location = self._login_server.handle_callback(url.query)
        if location is None:
            self.send_error(400)
            return

        self.send_response(302)
        self.send_header("Location", location)
        # The request URL carries an authorization code.
        self.send_header("Cache-Control", "no-store")
        self.send_header("Referrer-Policy", "no-referrer")
        self.end_headers()

    @override
    def log_message(self, format: str, *args: Any) -> None:
        """Silences the default logging to stderr."""


@final
class CallbackServer(socketserver.TCPServer):
    """A server on an ephemeral loopback port that receives the redirect."""

    def __init__(
        self,
        host: HostUrl,
        state: str,
        exchange: Callable[[dict[str, str]], TokenSet],
    ) -> None:
        super().__init__(("127.0.0.1", 0), _CallbackHandler)
        self._state = state
        self._exchange = exchange
        port = self.server_address[1]
        self.redirect_uri = f"http://127.0.0.1:{port}{_CALLBACK_PATH}"
        self.success_url = page_url(host, _SUCCESS_PATH)
        self.cancelled_url = page_url(host, _CANCELLED_PATH)

        # The tokens or the error, once the redirect has been handled.
        self._result: TokenSet | Exception | None = None

        # When the login gives up; set by wait().
        self._deadline = float("inf")

    @override
    def server_bind(self) -> None:
        # HTTPServer's version calls socket.getfqdn(), a reverse DNS lookup
        # that can take 30 s on macOS.
        socketserver.TCPServer.server_bind(self)
        self.server_name, self.server_port = self.server_address[:2]

    def remaining(self) -> float:
        """Returns the seconds left before the deadline."""
        return self._deadline - time.monotonic()

    def handle_callback(self, query: str) -> str | None:
        """Handles a request to the callback path.

        Args:
            query: The request's query string.

        Returns:
            The page to send the browser to, or None if the request
            is not the login's redirect.
        """
        # OAuth forbids repeating a parameter (RFC 6749 section 3.1).
        pairs = urllib.parse.parse_qsl(query, keep_blank_values=True)
        params = dict(pairs)
        if len(params) != len(pairs):
            return None

        # Other requests to the loopback port must not end the login.
        state = params.get("state", "")
        if not secrets.compare_digest(state.encode(), self._state.encode()):
            return None

        # Reply after the exchange so that a failed login never shows
        # the success page.
        try:
            self._result = self._exchange(params)
        except Exception as e:
            self._result = e
            return self.cancelled_url

        return self.success_url

    def wait(self, *, timeout: float) -> TokenSet:
        """Blocks until a redirect with the expected state has been handled."""
        self._deadline = time.monotonic() + timeout

        while self._result is None:
            remaining = self.remaining()
            if remaining <= 0:
                raise TimeoutError(
                    "Timed out waiting for the login to complete in the browser."
                )
            self.timeout = remaining
            self.handle_request()

        if isinstance(self._result, Exception):
            raise self._result
        return self._result
