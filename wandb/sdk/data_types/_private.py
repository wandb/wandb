from __future__ import annotations

import atexit
import os
import tempfile
from typing import TYPE_CHECKING

from wandb import util
from wandb.sdk.lib import runid

if TYPE_CHECKING:
    import numpy as np

# Staging directory, so we can encode raw data into files, then hash them before
# we put them into the Run directory to be uploaded.
MEDIA_TMP = tempfile.TemporaryDirectory("wandb-media")


def write_temp_wav(data: np.ndarray | list, sample_rate: int) -> str:
    """Write raw audio data to a temporary WAV file and return its path."""
    soundfile = util.get_module(
        "soundfile",
        required=(
            "Encoding raw audio requires the soundfile package. "
            'Install with "pip install wandb[media]" or "pip install soundfile".'
        ),
    )
    tmp_path = os.path.join(MEDIA_TMP.name, runid.generate_id() + ".wav")
    try:
        soundfile.write(tmp_path, data, sample_rate)
    except Exception:
        if os.path.exists(tmp_path):
            os.remove(tmp_path)
        raise
    return tmp_path


def _cleanup_media_tmp_dir() -> None:
    atexit.register(MEDIA_TMP.cleanup)
