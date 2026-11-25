"""`wandb login --browser`."""

from __future__ import annotations

import pathlib
from collections.abc import Iterator
from unittest.mock import MagicMock

import pytest
from wandb.apis.public.service_api import AuthenticateResponse, ServiceApi
from wandb.cli import cli
from wandb.sdk import wandb_setup
from wandb.sdk.lib import wbauth
from wandb.sdk.lib.wbauth import browser_login

from tests.unit_tests.test_lib.test_auth_browser_login import (
    FakeOAuthServer,
    make_token_set,
    mock_browser_login,
    serve_oauth,
)


@pytest.fixture(autouse=True)
def browser_is_usable(monkeypatch: pytest.MonkeyPatch) -> None:
    """Pin the browser check so it does not depend on this machine."""
    monkeypatch.setattr(browser_login, "can_open_browser", lambda: True)


@pytest.fixture
def oauth_server() -> Iterator[FakeOAuthServer]:
    with serve_oauth() as server:
        yield server


@pytest.fixture
def host(oauth_server: FakeOAuthServer) -> wbauth.HostUrl:
    return wbauth.HostUrl(oauth_server.host.url)


@pytest.fixture
def credentials_file() -> pathlib.Path:
    return pathlib.Path(wandb_setup.singleton().settings.credentials_file)


def token_exchanges(server: FakeOAuthServer) -> list[dict[str, str]]:
    return [request for request in server.received if request["path"] == "/oidc/token"]


def revoked_tokens(server: FakeOAuthServer) -> list[str]:
    return [
        request["token"]
        for request in server.received
        if request["path"] == "/oidc/revoke"
    ]


def stored_refresh_token(
    credentials_file: pathlib.Path,
    host: wbauth.HostUrl,
) -> str | None:
    tokens = browser_login.load_credentials(credentials_file, host)
    return tokens.refresh_token if tokens else None


@pytest.mark.usefixtures("local_settings", "skip_verify_login")
def test_browser_flag_uses_the_browser(
    runner,
    monkeypatch: pytest.MonkeyPatch,
    oauth_server: FakeOAuthServer,
    host: wbauth.HostUrl,
    credentials_file: pathlib.Path,
):
    monkeypatch.delenv("WANDB_API_KEY", raising=False)
    monkeypatch.delenv("WANDB_IDENTITY_TOKEN_FILE", raising=False)
    mock_browser_login(monkeypatch)

    result = runner.invoke(cli.cli, ["login", "--host", host.url, "--browser"])

    assert result.exit_code == 0, result.output
    [exchange] = token_exchanges(oauth_server)
    assert exchange["grant_type"] == "authorization_code"
    assert stored_refresh_token(credentials_file, host) == "wb_rt_new"
    assert isinstance(wbauth.session_credentials(host=host), wbauth.AuthBrowserLogin)
    saved_settings = wandb_setup.singleton().settings.read_system_settings()
    assert saved_settings.all().get("base_url") == host.url


@pytest.mark.usefixtures("local_settings", "skip_verify_login")
def test_browser_flag_reuses_the_stored_browser_login(
    runner,
    monkeypatch: pytest.MonkeyPatch,
    oauth_server: FakeOAuthServer,
    host: wbauth.HostUrl,
    credentials_file: pathlib.Path,
):
    mock_browser_login(monkeypatch)
    browser_login.save_credentials(credentials_file, host, make_token_set("wb_rt_old"))

    result = runner.invoke(cli.cli, ["login", "--host", host.url, "--browser"])

    assert result.exit_code == 0, result.output
    assert oauth_server.received == []
    assert stored_refresh_token(credentials_file, host) == "wb_rt_old"


@pytest.mark.usefixtures("local_settings")
def test_browser_flag_logs_in_again_when_the_stored_login_is_rejected(
    runner,
    monkeypatch: pytest.MonkeyPatch,
    oauth_server: FakeOAuthServer,
    host: wbauth.HostUrl,
    credentials_file: pathlib.Path,
):
    mock_browser_login(monkeypatch)
    browser_login.save_credentials(credentials_file, host, make_token_set("wb_rt_old"))

    def reject_the_old_login(
        self: ServiceApi,
        timeout: float | None = None,
    ) -> AuthenticateResponse:
        if stored_refresh_token(credentials_file, host) == "wb_rt_old":
            raise RuntimeError("revoked")
        return AuthenticateResponse(
            username="alice",
            default_entity="alice-team",
            teams=["alice-team"],
        )

    monkeypatch.setattr(ServiceApi, "authenticate", reject_the_old_login)

    result = runner.invoke(cli.cli, ["login", "--host", host.url, "--browser"])

    assert result.exit_code == 0, result.output
    assert revoked_tokens(oauth_server) == ["wb_rt_old"]
    assert stored_refresh_token(credentials_file, host) == "wb_rt_new"


@pytest.mark.usefixtures("local_settings", "skip_verify_login")
def test_browser_relogin_revokes_the_login_it_replaces(
    runner,
    monkeypatch: pytest.MonkeyPatch,
    oauth_server: FakeOAuthServer,
    host: wbauth.HostUrl,
    credentials_file: pathlib.Path,
):
    mock_browser_login(monkeypatch)
    browser_login.save_credentials(credentials_file, host, make_token_set("wb_rt_old"))

    result = runner.invoke(
        cli.cli,
        ["login", "--host", host.url, "--browser", "--relogin"],
    )

    assert result.exit_code == 0, result.output
    assert revoked_tokens(oauth_server) == ["wb_rt_old"]
    assert stored_refresh_token(credentials_file, host) == "wb_rt_new"


@pytest.mark.usefixtures("local_settings")
def test_browser_relogin_restores_the_previous_login_on_verify_failure(
    runner,
    monkeypatch: pytest.MonkeyPatch,
    oauth_server: FakeOAuthServer,
    host: wbauth.HostUrl,
    credentials_file: pathlib.Path,
):
    mock_browser_login(monkeypatch)
    browser_login.save_credentials(credentials_file, host, make_token_set("wb_rt_old"))
    monkeypatch.setattr(
        ServiceApi,
        "authenticate",
        MagicMock(side_effect=RuntimeError("rejected")),
    )

    result = runner.invoke(
        cli.cli,
        ["login", "--host", host.url, "--browser", "--relogin"],
    )

    assert result.exit_code == 1, result.output
    assert stored_refresh_token(credentials_file, host) == "wb_rt_old"
    assert revoked_tokens(oauth_server) == ["wb_rt_new"]
