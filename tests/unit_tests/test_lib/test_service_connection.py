from __future__ import annotations

import signal
import subprocess
import sys
from textwrap import dedent

import pytest


@pytest.mark.skipif(sys.platform == "win32", reason="Requires POSIX SIGTERM")
def test_sigterm_runs_atexit_hooks():
    script = dedent("""\
        import atexit
        import os
        import signal
        import time

        from wandb.sdk.lib.service.service_connection import _exit_on_sigterm

        atexit.register(print, "atexit ran")
        _exit_on_sigterm()
        os.kill(os.getpid(), signal.SIGTERM)
        time.sleep(60)
        """)

    result = subprocess.run(
        [sys.executable, "-c", script],
        capture_output=True,
        text=True,
    )

    assert result.returncode == 128 + signal.SIGTERM, result.stderr
    assert "atexit ran" in result.stdout


@pytest.mark.skipif(sys.platform == "win32", reason="Requires POSIX SIGTERM")
def test_sigterm_leaves_a_later_handler_alone():
    script = dedent("""\
        import os
        import signal

        from wandb.sdk.lib.service.service_connection import _exit_on_sigterm

        def handler(signum, frame):
            previous(signum, frame)

        _exit_on_sigterm()
        previous = signal.signal(signal.SIGTERM, handler)
        os.kill(os.getpid(), signal.SIGTERM)
        assert signal.getsignal(signal.SIGTERM) is handler
        """)

    result = subprocess.run(
        [sys.executable, "-c", script],
        capture_output=True,
        text=True,
    )

    assert result.returncode == 0, result.stderr
