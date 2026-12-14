from __future__ import annotations

import base64
import datetime
import hashlib
import secrets
import urllib.parse

import requests

from wandb.errors import AuthenticationError, term

from ..host_url import HostUrl
from . import browser
from .callback_server import _CallbackServer, _first, _page_url, _wait_for_login
from .credentials import TokenSet

# Must match CLIClientID in wandb-core.
CLI_CLIENT_ID = "wandb-cli"

LOGIN_TIMEOUT_SECONDS = 300.0
_EXCHANGE_TIMEOUT_SECONDS = 30.0
_REQUEST_TIMEOUT_SECONDS = 5.0

_CONSENT_PATH = "/cli-login"


def login(
    *,
    host: HostUrl,
    timeout: float = LOGIN_TIMEOUT_SECONDS,
    verify: bool | str = True,
) -> TokenSet:
    """Run a browser login.

    Args:
        host: The W&B server to log in to.
        timeout: How long to wait for the browser, in seconds.
        verify: Passed to `requests` to control TLS verification.

    Returns:
        The tokens issued for the login.

    Raises:
        AuthenticationError: If the login was denied or the server's
            response was malformed.
        TimeoutError: If the browser did not complete the login in time.
    """
    verifier, challenge = _pkce_pair()
    state = secrets.token_urlsafe(24)

    def exchange(params: dict[str, list[str]]) -> TokenSet:
        return _exchange_code(
            host,
            code=_authorization_code(params),
            redirect_uri=server.redirect_uri,
            verifier=verifier,
            # The code has already been sent, so allow at least a moment.
            timeout=min(_EXCHANGE_TIMEOUT_SECONDS, max(server.remaining(), 1.0)),
            verify=verify,
        )

    with _CallbackServer(
        host, state, exchange, request_timeout=_REQUEST_TIMEOUT_SECONDS
    ) as server:
        authorize_url = _authorize_url(
            host,
            redirect_uri=server.redirect_uri,
            state=state,
            challenge=challenge,
        )

        if browser._open_browser(authorize_url):
            term.termlog(f"Opened {authorize_url} in your browser.")
        else:
            term.termlog(f"Open this URL to log in:\n{authorize_url}")

        return _wait_for_login(server, timeout=timeout)


def revoke(
    *,
    host: HostUrl,
    refresh_token: str,
    timeout: float = 30.0,
    verify: bool | str = True,
) -> None:
    """Revoke a refresh token (RFC 7009), which ends the login.

    Revoking an unknown token succeeds, so it can be retried.

    Args:
        host: The W&B server that issued the token.
        refresh_token: The refresh token to revoke.
        timeout: How long to wait for the server, in seconds.
        verify: Passed to `requests` to control TLS verification.

    Raises:
        AuthenticationError: If the server refused.
    """
    try:
        response = requests.post(
            f"{host.url}/oidc/revoke",
            data={
                "client_id": CLI_CLIENT_ID,
                "token": refresh_token,
                "token_type_hint": "refresh_token",
            },
            timeout=timeout,
            verify=verify,
        )
    except requests.RequestException as e:
        raise AuthenticationError(f"Could not reach {host} to log out: {e}") from e

    if not response.ok:
        raise AuthenticationError(
            f"Failed to log out of {host}: {_error_detail(response)}"
        )


def _pkce_pair() -> tuple[str, str]:
    """Returns a (verifier, challenge) pair per RFC 7636 section 4."""
    verifier = secrets.token_urlsafe(64)
    digest = hashlib.sha256(verifier.encode("ascii")).digest()
    challenge = base64.urlsafe_b64encode(digest).rstrip(b"=").decode("ascii")
    return verifier, challenge


def _authorize_url(
    host: HostUrl,
    *,
    redirect_uri: str,
    state: str,
    challenge: str,
) -> str:
    """Returns the consent page URL, which posts the authorization request."""
    query = {
        "client_id": CLI_CLIENT_ID,
        "response_type": "code",
        "redirect_uri": redirect_uri,
        "state": state,
        "code_challenge": challenge,
        "code_challenge_method": "S256",
    }

    return f"{_page_url(host, _CONSENT_PATH)}?{urllib.parse.urlencode(query)}"


def _authorization_code(params: dict[str, list[str]]) -> str:
    if error := _first(params, "error"):
        description = _first(params, "error_description")
        raise AuthenticationError(f"Login was not completed: {description or error}")

    if not (code := _first(params, "code")):
        raise AuthenticationError(
            "Login response did not include an authorization code."
        )

    return code


def _exchange_code(
    host: HostUrl,
    *,
    code: str,
    redirect_uri: str,
    verifier: str,
    timeout: float = _EXCHANGE_TIMEOUT_SECONDS,
    verify: bool | str = True,
) -> TokenSet:
    try:
        response = requests.post(
            f"{host.url}/oidc/token",
            data={
                "grant_type": "authorization_code",
                "client_id": CLI_CLIENT_ID,
                "code": code,
                "redirect_uri": redirect_uri,
                "code_verifier": verifier,
            },
            timeout=timeout,
            verify=verify,
        )
    except requests.RequestException as e:
        raise AuthenticationError(f"Could not reach {host} to log in: {e}") from e

    if not response.ok:
        raise AuthenticationError(
            f"Failed to complete login with {host}: {_error_detail(response)}"
        )

    try:
        body = response.json()
    except ValueError:
        raise AuthenticationError(
            f"{host} returned a token response that was not JSON."
        ) from None

    if not isinstance(body, dict):
        raise AuthenticationError(f"{host} returned an incomplete token response.")

    access_token = body.get("access_token")
    refresh_token = body.get("refresh_token")
    # wandb-core can't read a file with a non-string token, and drops all of it.
    if (
        not isinstance(access_token, str)
        or not isinstance(refresh_token, str)
        or not access_token
        or not refresh_token
    ):
        raise AuthenticationError(f"{host} returned an incomplete token response.")

    try:
        lifetime = datetime.timedelta(seconds=int(body.get("expires_in") or 0))
    except (TypeError, ValueError, OverflowError):
        # Treat an unreadable lifetime as already expired; wandb-core refreshes.
        lifetime = datetime.timedelta(0)
    expires_at = datetime.datetime.now(datetime.timezone.utc) + lifetime

    return TokenSet(
        access_token=access_token,
        refresh_token=refresh_token,
        expires_at=expires_at,
    )


def _error_detail(response: requests.Response) -> str:
    """Returns the server's error description, or the HTTP status."""
    try:
        body = response.json()
    except ValueError:
        body = None

    if isinstance(body, dict):
        detail = body.get("error_description") or body.get("error")
        if isinstance(detail, str) and detail:
            return detail

    return f"HTTP {response.status_code}"
