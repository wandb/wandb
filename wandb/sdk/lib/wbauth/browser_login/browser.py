from __future__ import annotations

import os
import sys
import webbrowser
from typing import IO

from wandb import util
from wandb.sdk.lib import ipython


def can_open_browser() -> bool:
    """Returns whether a local browser can complete the loopback redirect."""
    if os.getenv("SSH_CONNECTION") or os.getenv("SSH_TTY"):
        return False

    if ipython.in_jupyter() or util._is_databricks():
        return False

    # Non-interactive processes, including most CI, should not wait.
    if not (_is_tty(sys.stdin) and _is_tty(sys.stderr)):
        return False

    # Without a display, webbrowser may pick a terminal browser.
    if sys.platform not in ("darwin", "win32") and not (
        os.getenv("DISPLAY") or os.getenv("WAYLAND_DISPLAY")
    ):
        return False

    try:
        webbrowser.get()
    except webbrowser.Error:
        return False

    return True


def _is_tty(stream: IO[str] | None) -> bool:
    """Returns whether a standard stream is a terminal.

    A standard stream is None when the process has no console, as under
    pythonw, and isatty() raises if the stream has been closed.
    """
    if stream is None:
        return False

    try:
        return stream.isatty()
    except ValueError:
        return False


def open_browser(url: str) -> bool:
    """Opens the URL in a browser and returns whether one was launched."""
    try:
        return webbrowser.open(url)
    except webbrowser.Error:
        return False
