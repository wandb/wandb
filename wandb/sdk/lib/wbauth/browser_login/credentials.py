"""Browser login credentials stored in the credentials file.

Tokens are saved under ``user_credentials`` in the credentials file, apart from
the identity token exchanges wandb-core keeps under ``credentials``. Only
wandb-core refreshes them, so a refresh token is never rotated from two places.
"""

from __future__ import annotations

import contextlib
import dataclasses
import datetime
import json
import os
import pathlib
import tempfile
from typing import Any

from typing_extensions import final

from wandb.errors import AuthenticationError

from ..host_url import HostUrl

_USER_CREDENTIALS_KEY = "user_credentials"

# wandb-core parses this as UTC.
_EXPIRES_AT_FORMAT = "%Y-%m-%d %H:%M:%S"


@final
@dataclasses.dataclass(frozen=True)
class TokenSet:
    """An access token and the refresh token that replaces it."""

    access_token: str
    refresh_token: str
    expires_at: datetime.datetime

    def to_json(self) -> dict[str, str]:
        return {
            "expires_at": self.expires_at.strftime(_EXPIRES_AT_FORMAT),
            "access_token": self.access_token,
            "refresh_token": self.refresh_token,
        }


def load_credentials(
    credentials_file: pathlib.Path,
    host: HostUrl,
) -> TokenSet | None:
    """Returns the browser login stored for a host, if there is one.

    Args:
        credentials_file: The path to the credentials file.
        host: The W&B server the login is for.
    """
    contents = _read_file(credentials_file)
    entry = _user_credentials(contents).get(host.url)
    if not isinstance(entry, dict):
        return None

    refresh_token = entry.get("refresh_token")
    if not isinstance(refresh_token, str) or not refresh_token:
        return None

    # An unusable access token is replaced on the next refresh.
    access_token = entry.get("access_token")
    if not isinstance(access_token, str):
        access_token = ""

    try:
        expires_at = datetime.datetime.strptime(
            entry.get("expires_at", ""), _EXPIRES_AT_FORMAT
        ).replace(tzinfo=datetime.timezone.utc)
    except (TypeError, ValueError):
        # Treat an unreadable timestamp as expired; the refresh token still works.
        expires_at = datetime.datetime.now(datetime.timezone.utc)

    return TokenSet(
        access_token=access_token,
        refresh_token=refresh_token,
        expires_at=expires_at,
    )


def save_credentials(
    credentials_file: pathlib.Path,
    host: HostUrl,
    tokens: TokenSet,
) -> None:
    """Stores a browser login, leaving every other entry in the file alone.

    Args:
        credentials_file: The path to the credentials file.
        host: The W&B server the login is for.
        tokens: The tokens to store.
    """
    contents = _read_file(credentials_file, strict=True)
    _user_credentials(contents)[host.url] = tokens.to_json()
    _write_file(credentials_file, contents)


def clear_credentials(
    credentials_file: pathlib.Path,
    host: HostUrl,
) -> TokenSet | None:
    """Removes the stored login for a host and returns what was removed.

    An identity token exchange for the same host is left in place.

    Args:
        credentials_file: The path to the credentials file.
        host: The W&B server the login is for.
    """
    contents = _read_file(credentials_file, strict=True)
    existing = load_credentials(credentials_file, host)
    if _user_credentials(contents).pop(host.url, None) is not None:
        _write_file(credentials_file, contents)
    return existing


def _read_file(path: pathlib.Path, *, strict: bool = False) -> dict[str, Any]:
    """Reads the credentials file, keeping entries this module does not own.

    A missing file is treated as empty. So is an unreadable one, unless
    `strict` is set; callers that write the file back must set it so a bad
    read never replaces other logins with an empty file.

    Raises:
        AuthenticationError: If `strict` and the file exists but can't be
            read or parsed.
    """
    contents: Any = {}
    try:
        contents = json.loads(path.read_text())
    except FileNotFoundError:
        pass
    except (OSError, ValueError) as e:
        if strict:
            raise AuthenticationError(
                f"Could not read the credentials file {path}: {e}"
            ) from e

    if not isinstance(contents, dict):
        if strict and contents is not None:
            raise AuthenticationError(
                f"The credentials file {path} is not a JSON object."
            )
        contents = {}

    # Older readers expect this map to be present.
    if not isinstance(contents.get("credentials"), dict):
        contents["credentials"] = {}
    return contents


def _user_credentials(contents: dict[str, Any]) -> dict[str, Any]:
    """Returns the user login map in the file contents, creating it if absent."""
    credentials = contents.get(_USER_CREDENTIALS_KEY)
    if not isinstance(credentials, dict):
        credentials = {}
        contents[_USER_CREDENTIALS_KEY] = credentials
    return credentials


def _write_file(path: pathlib.Path, contents: dict[str, Any]) -> None:
    """Replaces the credentials file atomically.

    A partial write would lose a refresh token that cannot be recovered.

    Raises:
        AuthenticationError: If the file can't be written.
    """
    temp_path = None
    try:
        path.parent.mkdir(parents=True, exist_ok=True)
        handle, temp_name = tempfile.mkstemp(
            dir=path.parent,
            prefix=".credentials-",
            suffix=".json",
        )
        temp_path = pathlib.Path(temp_name)
        with os.fdopen(handle, "w") as file:
            json.dump(contents, file, indent=2)
            file.flush()
            os.fsync(file.fileno())
        temp_path.chmod(0o600)
        temp_path.replace(path)
    except OSError as e:
        raise AuthenticationError(
            f"Could not write the credentials file {path}: {e}"
        ) from e
    finally:
        # Gone already after a successful replace.
        if temp_path:
            with contextlib.suppress(OSError):
                temp_path.unlink(missing_ok=True)
