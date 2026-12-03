"""Browser login flow and the credentials file it writes."""

from __future__ import annotations

import asyncio
import contextlib
import dataclasses
import datetime
import http.client
import json
import pathlib
import platform
import socket
import threading
import time
import types
import urllib.parse
import webbrowser
from collections.abc import Callable, Iterator

import fastapi
import fastapi.responses
import pytest
import uvicorn
from wandb import util
from wandb.errors import AuthenticationError
from wandb.sdk.lib import ipython
from wandb.sdk.lib.wbauth import browser_login
from wandb.sdk.lib.wbauth.host_url import HostUrl

HOST = HostUrl("https://test-host")

TOKEN_RESPONSE = {
    "access_token": "wb_at_new",
    "refresh_token": "wb_rt_new",
    "expires_in": 3600,
    "token_type": "bearer",
}


@dataclasses.dataclass
class FakeOAuthServer:
    """A fake W&B server for the OAuth endpoints.

    Every request is recorded in `received` as its path plus its form fields.
    Each one is answered with `status` and `body`; a `body` of None sends an
    empty response.
    """

    host: HostUrl = HOST
    """The server's address, set once it is serving."""

    status: int = 200
    body: object = dataclasses.field(default_factory=lambda: dict(TOKEN_RESPONSE))
    received: list[dict[str, str]] = dataclasses.field(default_factory=list)

    def to_fast_api(self) -> fastapi.FastAPI:
        """Returns an ASGI app implemented by this backend."""
        app = fastapi.FastAPI()
        app.post("/oidc/token")(self._respond)
        app.post("/oidc/revoke")(self._respond)
        return app

    async def _respond(self, request: fastapi.Request) -> fastapi.Response:
        form = urllib.parse.parse_qsl((await request.body()).decode())
        self.received.append({"path": request.url.path, **dict(form)})

        if self.body is None:
            return fastapi.Response(status_code=self.status)
        return fastapi.responses.JSONResponse(self.body, status_code=self.status)


@contextlib.contextmanager
def serve_oauth(
    ssl_certfile: str | None = None,
    ssl_keyfile: str | None = None,
) -> Iterator[FakeOAuthServer]:
    """Serves a FakeOAuthServer on a loopback port."""
    backend = FakeOAuthServer()
    server = uvicorn.Server(
        uvicorn.Config(
            backend.to_fast_api(),
            host="127.0.0.1",
            port=0,
            log_level="warning",
            ssl_certfile=ssl_certfile,
            ssl_keyfile=ssl_keyfile,
        )
    )
    thread = threading.Thread(target=asyncio.run, args=[server.serve()])
    thread.start()
    try:
        deadline = time.monotonic() + 10
        while not server.started:
            assert time.monotonic() < deadline, "The fake server failed to start."
            time.sleep(0.01)

        port = server.servers[0].sockets[0].getsockname()[1]
        scheme = "https" if ssl_certfile else "http"
        backend.host = HostUrl(
            f"{scheme}://127.0.0.1:{port}",
            app_url="https://test-app",
        )
        yield backend
    finally:
        server.should_exit = True
        thread.join(timeout=30)


@pytest.fixture
def oauth_server() -> Iterator[FakeOAuthServer]:
    with serve_oauth() as backend:
        yield backend


@pytest.fixture
def tls_oauth_server(
    assets_path: Callable[[str], pathlib.Path],
) -> Iterator[FakeOAuthServer]:
    certs = assets_path("ssl_certs")
    [cert] = certs.glob("*.0")

    with serve_oauth(
        ssl_certfile=str(cert),
        ssl_keyfile=str(certs / "localhost.key"),
    ) as backend:
        yield backend


class FakeBrowser:
    """Stands in for the browser, approving the login immediately.

    Instead of opening the consent page, sends the redirects the authorization
    server would to the CLI's loopback server.

    This needs no thread: login() opens the browser and then handles requests,
    so `open` sends each request without waiting for its reply, and `replies`
    reads them once login() returns.
    """

    def __init__(self) -> None:
        self.consent_url = ""
        self.consent_query: dict[str, str] = {}

        # Each redirect has the login's state unless it sets its own.
        self.callbacks: list[dict[str, str]] = [{"code": "auth-code"}]

        self.connections: list[http.client.HTTPConnection] = []

    def open(self, url: str) -> bool:
        self.consent_url = url
        self.consent_query = dict(
            urllib.parse.parse_qsl(urllib.parse.urlsplit(url).query)
        )
        redirect_uri = urllib.parse.urlsplit(self.consent_query["redirect_uri"])

        for callback in self.callbacks:
            query = {"state": self.consent_query["state"], **callback}
            connection = http.client.HTTPConnection(
                "127.0.0.1",
                redirect_uri.port,
                timeout=10,
            )
            connection.request(
                "GET",
                f"{redirect_uri.path}?{urllib.parse.urlencode(query)}",
            )
            self.connections.append(connection)

        return True

    def replies(self) -> list[tuple[int, str | None]]:
        """Returns the status and Location of each redirect's reply."""
        replies: list[tuple[int, str | None]] = []
        for connection in self.connections:
            with connection.getresponse() as response:
                response.read()
                replies.append((response.status, response.getheader("Location")))
        return replies


@pytest.fixture
def browser(monkeypatch: pytest.MonkeyPatch) -> Iterator[FakeBrowser]:
    fake = FakeBrowser()
    monkeypatch.setattr(browser_login, "_open_browser", fake.open)

    yield fake

    for connection in fake.connections:
        connection.close()


def test_login_exchanges_the_code_for_tokens(
    oauth_server: FakeOAuthServer,
    browser: FakeBrowser,
):
    tokens = browser_login.login(host=oauth_server.host, timeout=10)

    assert tokens.access_token == "wb_at_new"
    assert tokens.refresh_token == "wb_rt_new"

    [sent] = oauth_server.received
    assert sent["path"] == "/oidc/token"
    assert sent["grant_type"] == "authorization_code"
    assert sent["code"] == "auth-code"
    assert sent["client_id"] == browser_login.CLI_CLIENT_ID


def test_loopback_hands_the_tab_off_to_the_success_page(
    oauth_server: FakeOAuthServer,
    browser: FakeBrowser,
):
    browser_login.login(host=oauth_server.host, timeout=10)

    assert browser.replies() == [(302, "https://test-app/cli-login-success")]


@pytest.mark.parametrize(
    "query, message",
    [
        (
            {"error": "access_denied", "error_description": "You cancelled."},
            "You cancelled.",
        ),
        ({"error": "server_error", "error_description": "Oops."}, "Oops."),
        ({"error": "invalid_scope"}, "invalid_scope"),
        ({"foo": "bar"}, "did not include an authorization code"),
    ],
)
def test_loopback_hands_a_failed_login_off_to_the_cancelled_page(
    oauth_server: FakeOAuthServer,
    browser: FakeBrowser,
    query: dict[str, str],
    message: str,
):
    browser.callbacks = [query]

    with pytest.raises(AuthenticationError, match=message):
        browser_login.login(host=oauth_server.host, timeout=10)

    assert browser.replies() == [(302, "https://test-app/cli-login-cancelled")]
    assert oauth_server.received == []


def test_loopback_hands_a_failed_exchange_off_to_the_cancelled_page(
    oauth_server: FakeOAuthServer,
    browser: FakeBrowser,
):
    oauth_server.status = 400
    oauth_server.body = {"error": "invalid_grant", "error_description": "Code expired."}

    with pytest.raises(AuthenticationError, match="Code expired."):
        browser_login.login(host=oauth_server.host, timeout=10)

    assert browser.replies() == [(302, "https://test-app/cli-login-cancelled")]


def _unused_exchange(params: dict[str, list[str]]) -> browser_login.TokenSet:
    raise AssertionError("no login ran")


@pytest.mark.parametrize(
    ("app_url", "consent", "root"),
    [
        # Forge serves the app under a path, and the login pages at the root.
        (
            "https://forge.coreweave.com/wandb",
            "https://forge.coreweave.com/cli-login",
            "https://forge.coreweave.com",
        ),
        ("https://test-app", "https://test-app/cli-login", "https://test-app"),
    ],
)
def test_login_pages_are_served_from_the_host_root(
    app_url: str, consent: str, root: str
):
    host = HostUrl("https://test-host", app_url=app_url)

    authorize_url = browser_login._authorize_url(
        host, redirect_uri="http://127.0.0.1/callback", state="s", challenge="c"
    )
    with browser_login._CallbackServer(host, "s", _unused_exchange) as server:
        assert server.success_url == f"{root}/cli-login-success"
        assert server.cancelled_url == f"{root}/cli-login-cancelled"
    assert authorize_url.startswith(f"{consent}?")


def test_callback_server_does_not_look_up_its_hostname(
    monkeypatch: pytest.MonkeyPatch,
):
    def getfqdn(name: str = "") -> str:
        raise AssertionError("reverse DNS can take over 30 seconds")

    monkeypatch.setattr(socket, "getfqdn", getfqdn)

    with browser_login._CallbackServer(HOST, "s", _unused_exchange) as server:
        assert server.redirect_uri.startswith("http://127.0.0.1:")


def test_login_opens_the_consent_page_with_a_pkce_challenge(
    oauth_server: FakeOAuthServer,
    browser: FakeBrowser,
):
    browser_login.login(host=oauth_server.host, timeout=10)

    captured = browser.consent_query
    assert urllib.parse.urlsplit(browser.consent_url).path == "/cli-login"
    assert urllib.parse.urlsplit(captured["redirect_uri"]).hostname == "127.0.0.1"
    assert captured["response_type"] == "code"
    assert captured["code_challenge_method"] == "S256"
    assert captured["code_challenge"]
    assert "code_verifier" not in captured
    assert oauth_server.received[0]["code_verifier"]


def test_login_ignores_a_callback_with_the_wrong_state(
    oauth_server: FakeOAuthServer,
    browser: FakeBrowser,
):
    browser.callbacks = [
        {"code": "stray-code", "state": "not-the-state-we-sent"},
        {"code": "stray-code", "state": "\u00e9"},
        {"code": "stray-code", "state": ""},
        {"code": "auth-code"},
    ]

    browser_login.login(host=oauth_server.host, timeout=10)

    assert [status for status, _ in browser.replies()] == [400, 400, 400, 302]
    assert [request["code"] for request in oauth_server.received] == ["auth-code"]


def test_login_is_not_stalled_by_an_idle_connection(
    monkeypatch: pytest.MonkeyPatch,
    oauth_server: FakeOAuthServer,
    browser: FakeBrowser,
):
    monkeypatch.setattr(browser_login._CallbackHandler, "timeout", 0.1)
    idle_connections: list[socket.socket] = []

    def connect_and_stay_silent(url: str) -> bool:
        query = dict(urllib.parse.parse_qsl(urllib.parse.urlsplit(url).query))
        port = urllib.parse.urlsplit(query["redirect_uri"]).port
        idle_connections.append(socket.create_connection(("127.0.0.1", port)))
        return browser.open(url)

    monkeypatch.setattr(browser_login, "_open_browser", connect_and_stay_silent)

    try:
        tokens = browser_login.login(host=oauth_server.host, timeout=10)
    finally:
        for connection in idle_connections:
            connection.close()

    assert tokens.refresh_token == "wb_rt_new"


def test_login_timeout_bounds_an_idle_connection(monkeypatch: pytest.MonkeyPatch):
    # Without the bound, the idle connection would hold the login this long.
    monkeypatch.setattr(browser_login._CallbackHandler, "timeout", 60.0)
    idle_connections: list[socket.socket] = []

    def connect_and_stay_silent(url: str) -> bool:
        query = dict(urllib.parse.parse_qsl(urllib.parse.urlsplit(url).query))
        port = urllib.parse.urlsplit(query["redirect_uri"]).port
        idle_connections.append(socket.create_connection(("127.0.0.1", port)))
        return True

    monkeypatch.setattr(browser_login, "_open_browser", connect_and_stay_silent)

    start = time.monotonic()
    try:
        with pytest.raises(TimeoutError):
            browser_login.login(host=HOST, timeout=0.3)
    finally:
        for connection in idle_connections:
            connection.close()

    assert time.monotonic() - start < 30


@pytest.mark.parametrize(
    "body",
    [
        pytest.param({"access_token": "wb_at_new"}, id="no-refresh-token"),
        pytest.param({"refresh_token": "wb_rt_new"}, id="no-access-token"),
        pytest.param(
            {"access_token": "", "refresh_token": "wb_rt_new"},
            id="empty-access-token",
        ),
        pytest.param(
            {"access_token": ["wb_at_new"], "refresh_token": "wb_rt_new"},
            id="list-access-token",
        ),
        pytest.param(
            {"access_token": "wb_at_new", "refresh_token": 123},
            id="int-refresh-token",
        ),
    ],
)
def test_login_rejects_an_incomplete_token_response(
    oauth_server: FakeOAuthServer,
    browser: FakeBrowser,
    body: dict[str, object],
):
    oauth_server.body = body

    with pytest.raises(AuthenticationError, match="incomplete token response"):
        browser_login.login(host=oauth_server.host, timeout=10)


@pytest.mark.filterwarnings("ignore::urllib3.exceptions.InsecureRequestWarning")
def test_login_honors_disabled_tls_verification(
    tls_oauth_server: FakeOAuthServer,
    browser: FakeBrowser,
):
    tokens = browser_login.login(host=tls_oauth_server.host, timeout=10, verify=False)

    assert tokens.refresh_token == "wb_rt_new"


def test_login_verifies_tls_by_default(
    tls_oauth_server: FakeOAuthServer,
    browser: FakeBrowser,
):
    with pytest.raises(AuthenticationError, match="Could not reach"):
        browser_login.login(host=tls_oauth_server.host, timeout=10)

    assert tls_oauth_server.received == []


def test_login_times_out_waiting_for_the_browser(monkeypatch: pytest.MonkeyPatch):
    monkeypatch.setattr(browser_login, "_open_browser", lambda url: True)

    with pytest.raises(TimeoutError):
        browser_login.login(host=HOST, timeout=0.1)


def make_token_set(refresh_token: str = "wb_rt_stored") -> browser_login.TokenSet:
    return browser_login.TokenSet(
        access_token="wb_at_stored",
        refresh_token=refresh_token,
        expires_at=datetime.datetime(2030, 1, 1, tzinfo=datetime.timezone.utc),
    )


def test_credentials_round_trip(tmp_path: pathlib.Path):
    path = tmp_path / "credentials.json"

    browser_login.save_credentials(path, HOST, make_token_set())
    loaded = browser_login.load_credentials(path, HOST)

    assert loaded == make_token_set()


def test_credentials_are_written_where_core_can_read_them(tmp_path: pathlib.Path):
    path = tmp_path / "credentials.json"

    browser_login.save_credentials(path, HOST, make_token_set())

    contents = json.loads(path.read_text())
    assert contents == {
        "credentials": {},
        "user_credentials": {
            "https://test-host": {
                "expires_at": "2030-01-01 00:00:00",
                "access_token": "wb_at_stored",
                "refresh_token": "wb_rt_stored",
            }
        },
    }


@pytest.mark.parametrize("contents", ["{not json", "[]"])
def test_saving_and_clearing_do_not_overwrite_a_corrupt_file(
    tmp_path: pathlib.Path, contents: str
):
    path = tmp_path / "credentials.json"
    path.write_text(contents)

    with pytest.raises(AuthenticationError):
        browser_login.save_credentials(path, HOST, make_token_set())
    with pytest.raises(AuthenticationError):
        browser_login.clear_credentials(path, HOST)

    assert path.read_text() == contents


def test_saving_leaves_an_identity_token_exchange_alone(tmp_path: pathlib.Path):
    path = tmp_path / "credentials.json"
    workload = {
        "expires_at": "2030-01-01 00:00:00",
        "access_token": "wb_at_federated",
        "refresh_token": "wb_rt_federated",
    }
    path.write_text(json.dumps({"credentials": {"https://test-host": workload}}))

    browser_login.save_credentials(path, HOST, make_token_set())
    browser_login.clear_credentials(path, HOST)

    contents = json.loads(path.read_text())
    assert contents["credentials"] == {"https://test-host": workload}
    assert contents["user_credentials"] == {}


def test_saving_reports_a_file_that_cannot_be_written(
    monkeypatch: pytest.MonkeyPatch, tmp_path: pathlib.Path
):
    def deny(*args: object, **kwargs: object) -> None:
        raise PermissionError("denied")

    monkeypatch.setattr(pathlib.Path, "replace", deny)

    with pytest.raises(AuthenticationError, match="Could not write"):
        browser_login.save_credentials(
            tmp_path / "credentials.json", HOST, make_token_set()
        )

    assert not [p for p in tmp_path.iterdir() if p.name.startswith(".credentials-")]


@pytest.mark.skipif(
    platform.system() == "Windows",
    reason="Windows does not use POSIX file permission bits",
)
def test_credentials_are_not_world_readable(tmp_path: pathlib.Path):
    path = tmp_path / "credentials.json"

    browser_login.save_credentials(path, HOST, make_token_set())

    assert path.stat().st_mode & 0o077 == 0


def test_saving_leaves_other_hosts_alone(tmp_path: pathlib.Path):
    path = tmp_path / "credentials.json"
    other = HostUrl("https://other-host")

    browser_login.save_credentials(path, other, make_token_set("wb_rt_other"))
    browser_login.save_credentials(path, HOST, make_token_set())

    assert browser_login.load_credentials(path, other).refresh_token == "wb_rt_other"
    assert browser_login.load_credentials(path, HOST).refresh_token == "wb_rt_stored"


def test_loading_a_host_that_is_not_stored(tmp_path: pathlib.Path):
    path = tmp_path / "credentials.json"
    browser_login.save_credentials(
        path, HostUrl("https://other-host"), make_token_set()
    )

    assert browser_login.load_credentials(path, HOST) is None


def test_loading_a_missing_file(tmp_path: pathlib.Path):
    assert browser_login.load_credentials(tmp_path / "nope.json", HOST) is None


def test_loading_a_corrupt_file(tmp_path: pathlib.Path):
    path = tmp_path / "credentials.json"
    path.write_text("{not json")

    assert browser_login.load_credentials(path, HOST) is None


def write_user_credentials(path: pathlib.Path, entry: dict[str, object]) -> None:
    path.write_text(json.dumps({"user_credentials": {HOST.url: entry}}))


@pytest.mark.parametrize("refresh_token", [None, "", 123, ["wb_rt_stored"]])
def test_loading_ignores_an_unusable_refresh_token(
    tmp_path: pathlib.Path, refresh_token: object
):
    path = tmp_path / "credentials.json"
    write_user_credentials(
        path,
        {
            "expires_at": "2030-01-01 00:00:00",
            "access_token": "wb_at_stored",
            "refresh_token": refresh_token,
        },
    )

    assert browser_login.load_credentials(path, HOST) is None


def test_loading_drops_an_unusable_access_token(tmp_path: pathlib.Path):
    path = tmp_path / "credentials.json"
    write_user_credentials(
        path,
        {
            "expires_at": "2030-01-01 00:00:00",
            "access_token": ["wb_at_stored"],
            "refresh_token": "wb_rt_stored",
        },
    )

    loaded = browser_login.load_credentials(path, HOST)

    assert loaded is not None
    assert loaded.access_token == ""
    assert loaded.refresh_token == "wb_rt_stored"


def test_loading_ignores_an_identity_token_entry(tmp_path: pathlib.Path):
    path = tmp_path / "credentials.json"
    path.write_text(
        json.dumps(
            {
                "credentials": {
                    "https://test-host": {
                        "expires_at": "2030-01-01 00:00:00",
                        "access_token": "wb_at_federated",
                        "refresh_token": "wb_rt_federated",
                    }
                }
            }
        )
    )

    assert browser_login.load_credentials(path, HOST) is None


def test_clearing_removes_and_returns_the_login(tmp_path: pathlib.Path):
    path = tmp_path / "credentials.json"
    browser_login.save_credentials(path, HOST, make_token_set())

    cleared = browser_login.clear_credentials(path, HOST)

    assert cleared.refresh_token == "wb_rt_stored"
    assert browser_login.load_credentials(path, HOST) is None


def test_clearing_when_not_logged_in(tmp_path: pathlib.Path):
    assert browser_login.clear_credentials(tmp_path / "nope.json", HOST) is None


@pytest.fixture
def browser_available(monkeypatch: pytest.MonkeyPatch) -> None:
    """Make every check in can_open_browser pass, so a test can fail just one."""
    monkeypatch.delenv("SSH_CONNECTION", raising=False)
    monkeypatch.delenv("SSH_TTY", raising=False)
    monkeypatch.setenv("DISPLAY", ":0")
    monkeypatch.delenv("WAYLAND_DISPLAY", raising=False)
    monkeypatch.setattr(ipython, "in_jupyter", lambda: False)
    monkeypatch.setattr(util, "_is_databricks", lambda: False)
    monkeypatch.setattr(browser_login.webbrowser, "get", lambda: object())
    monkeypatch.setattr(
        browser_login,
        "sys",
        types.SimpleNamespace(
            platform="linux",
            stdin=types.SimpleNamespace(isatty=lambda: True),
            stderr=types.SimpleNamespace(isatty=lambda: True),
        ),
    )


def _closed_isatty() -> bool:
    raise ValueError("I/O operation on closed file")


def _no_browser() -> object:
    raise webbrowser.Error("could not locate runnable browser")


def test_can_open_browser_when_nothing_prevents_it(browser_available: None):
    assert browser_login.can_open_browser() is True


@pytest.mark.parametrize(
    "prevent",
    [
        pytest.param(
            lambda mp: mp.setenv("SSH_CONNECTION", "10.0.0.1 22 10.0.0.2 22"),
            id="ssh-connection",
        ),
        pytest.param(lambda mp: mp.setenv("SSH_TTY", "/dev/pts/0"), id="ssh-tty"),
        pytest.param(
            lambda mp: mp.setattr(ipython, "in_jupyter", lambda: True),
            id="jupyter",
        ),
        pytest.param(
            lambda mp: mp.setattr(util, "_is_databricks", lambda: True),
            id="databricks",
        ),
        pytest.param(
            lambda mp: mp.setattr(browser_login.sys.stdin, "isatty", lambda: False),
            id="stdin-not-a-tty",
        ),
        pytest.param(
            lambda mp: mp.setattr(browser_login.sys.stderr, "isatty", lambda: False),
            id="stderr-not-a-tty",
        ),
        pytest.param(
            lambda mp: mp.setattr(browser_login.sys, "stdin", None),
            id="stdin-is-none",
        ),
        pytest.param(
            lambda mp: mp.setattr(browser_login.sys, "stderr", None),
            id="stderr-is-none",
        ),
        pytest.param(
            lambda mp: mp.setattr(browser_login.sys.stdin, "isatty", _closed_isatty),
            id="stdin-is-closed",
        ),
        pytest.param(
            lambda mp: mp.setattr(browser_login.sys.stderr, "isatty", _closed_isatty),
            id="stderr-is-closed",
        ),
        pytest.param(lambda mp: mp.delenv("DISPLAY"), id="no-display"),
        pytest.param(
            lambda mp: mp.setattr(browser_login.webbrowser, "get", _no_browser),
            id="no-browser",
        ),
    ],
)
def test_can_open_browser_rejects(
    browser_available: None,
    monkeypatch: pytest.MonkeyPatch,
    prevent: Callable[[pytest.MonkeyPatch], None],
):
    prevent(monkeypatch)

    assert browser_login.can_open_browser() is False


def test_revoke_sends_the_refresh_token(oauth_server: FakeOAuthServer):
    oauth_server.body = {}

    browser_login.revoke(host=oauth_server.host, refresh_token="wb_rt_stored")

    [sent] = oauth_server.received
    assert sent["path"] == "/oidc/revoke"
    assert sent["client_id"] == browser_login.CLI_CLIENT_ID
    assert sent["token"] == "wb_rt_stored"
    assert sent["token_type_hint"] == "refresh_token"


def test_revoke_reports_a_failure(oauth_server: FakeOAuthServer):
    oauth_server.status = 500
    oauth_server.body = None

    with pytest.raises(AuthenticationError, match="Failed to log out"):
        browser_login.revoke(host=oauth_server.host, refresh_token="wb_rt_stored")
