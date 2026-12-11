from __future__ import annotations

import functools
import logging
import os
import pathlib
import subprocess
from collections.abc import Sequence
from io import BytesIO
from typing import TYPE_CHECKING, Any, Literal

import wandb
from wandb import env, util
from wandb.sdk import wandb_setup
from wandb.sdk.lib import filesystem, printer, printer_asyncio, runid

from . import _dtypes
from ._private import MEDIA_TMP
from .audio import Audio
from .base_types.media import BatchableMedia

if TYPE_CHECKING:  # pragma: no cover
    from typing import TextIO

    import numpy as np

    from wandb.sdk.artifacts.artifact import Artifact

    from ..wandb_run import Run as LocalRun


def _should_print_spinner() -> bool:
    settings = wandb_setup.singleton().settings_if_loaded
    if settings and (settings.quiet or settings.silent):
        return False

    return not env.is_quiet() and not env.is_silent()


# This helper function is a workaround for the issue discussed here:
# https://github.com/wandb/wandb/issues/3472
#
# Essentially, the issue is that moviepy's write_gif function fails to close
# the open write / file descriptor returned from `imageio.save`. The following
# function is a simplified copy of the function in the moviepy source code.
# See https://github.com/Zulko/moviepy/blob/7e3e8bb1b739eb6d1c0784b0cb2594b587b93b39/moviepy/video/io/gif_writers.py#L428
#
# Except, we close the writer!
def write_gif_with_image_io(clip: Any, filename: str, fps: int | None = None) -> None:
    from packaging.version import parse

    imageio = util.get_module(
        "imageio",
        required='wandb.Video requires imageio when passing raw data. Install with "pip install wandb[media]"',
    )

    if parse(imageio.__version__) < parse("2.28.1"):
        raise ValueError(
            "imageio version 2.28.1 or higher is required to encode gifs. "
            "Please upgrade imageio with `pip install imageio>=2.28.1`"
        )

    writer = imageio.save(
        filename,
        quantizer=0,
        palettesize=256,
        loop=0,
        duration=1000 / clip.fps,
    )

    for frame in clip.iter_frames(fps=fps, dtype="uint8"):
        writer.append_data(frame)

    writer.close()


class Video(BatchableMedia):
    """A class for logging videos to W&B."""

    _log_type = "video-file"
    EXTS = ("gif", "mp4", "webm", "ogg")
    _width: int | None
    _height: int | None

    @staticmethod
    def _require_format(
        format: str | None,
        source_description: str,
        audio: Audio | None,
    ) -> str:
        """Validate a `format` argument that is required for the given source.

        <!-- lazydoc-ignore -->
        """
        if format is None:
            raise ValueError(
                f"wandb.Video requires a `format` argument when initializing "
                f"with {source_description}."
            )
        if format not in Video.EXTS:
            raise ValueError(
                "wandb.Video accepts {} formats".format(", ".join(Video.EXTS))
            )
        if format == "gif" and audio is not None:
            raise ValueError("wandb.Video does not support audio for the gif format.")
        return format

    def __init__(
        self,
        data_or_path: str | pathlib.Path | np.ndarray | TextIO | BytesIO,
        caption: str | None = None,
        fps: int | None = None,
        format: Literal["gif", "mp4", "webm", "ogg"] | None = None,
        audio: Audio | None = None,
    ):
        """Initialize a W&B Video object.

        Args:
            data_or_path: Video can be initialized with a path to a file or an io object.
                Video can be initialized with a numpy tensor. The numpy tensor
                must be either 4 dimensional or 5 dimensional.
                The dimensions should be (number of frames, channel, height, width) or
                (batch, number of frames, channel, height, width)
                The format parameter must be specified with the format argument
                when initializing with a numpy array
                or io object.
            caption: Caption associated with the video for display.
            fps: The frame rate to use when encoding raw video frames.
                Default value is 4.
                This parameter has no effect when data_or_path is a string, or bytes.
            format: Format of video, necessary if initializing with a numpy array
                or io object. This parameter will be used to determine the format
                to use when encoding the video data. Accepted values are "gif",
                "mp4", "webm", or "ogg".
            audio: A `wandb.Audio` to use as the video's audio track. It replaces
                any audio already in the video. It is cut off at the end of the
                video if it is longer, and followed by silence if it is shorter. Not supported for the "gif" format.

        Examples:
        Log a numpy array as a video

        ```python
        import numpy as np
        import wandb

        with wandb.init() as run:
            # axes are (number of frames, channel, height, width)
            frames = np.random.randint(
                low=0, high=256, size=(10, 3, 100, 100), dtype=np.uint8
            )
            run.log({"video": wandb.Video(frames, format="mp4", fps=4)})
        ```

        Log a numpy array as a video with an audio track

        ```python
        import numpy as np
        import wandb

        with wandb.init() as run:
            # axes are (number of frames, channel, height, width)
            frames = np.random.randint(
                low=0, high=256, size=(10, 3, 100, 100), dtype=np.uint8
            )
            # one second of a 440 Hz tone
            sample_rate = 44100
            samples = np.sin(2 * np.pi * 440 * np.arange(sample_rate) / sample_rate)
            audio = wandb.Audio(samples, sample_rate=sample_rate)
            run.log({"video": wandb.Video(frames, format="mp4", fps=10, audio=audio)})
        ```
        """
        super().__init__(caption=caption)

        self._width = None
        self._height = None
        self._channels = None

        if isinstance(data_or_path, (BytesIO, str)) and fps:
            msg = (
                "`fps` argument does not affect the frame rate of the video "
                "when providing a file path or raw bytes."
            )
            wandb.termwarn(msg)

        if isinstance(data_or_path, BytesIO):
            self._format = self._require_format(
                format, "raw bytes (an io object)", audio
            )
            filename = os.path.join(
                MEDIA_TMP.name, runid.generate_id() + "." + self._format
            )
            with open(filename, "wb") as f:
                f.write(data_or_path.read())
            self._set_file(filename, is_tmp=True)
        elif isinstance(data_or_path, (str, pathlib.Path)):
            data_or_path = str(data_or_path)

            _, ext = os.path.splitext(data_or_path)
            self._format = self._require_format(ext[1:].lower(), "a file path", audio)
            self._set_file(data_or_path, is_tmp=False)
            # ffprobe -v error -select_streams v:0 -show_entries stream=width,height -of csv=p=0 data_or_path
        else:
            self._format = self._require_format(format, "a numpy array", audio)
            if hasattr(data_or_path, "numpy"):  # TF data eager tensors
                self.data = data_or_path.numpy()
            elif util.is_numpy_array(data_or_path):
                self.data = data_or_path
            else:
                raise ValueError(
                    "wandb.Video accepts a file path or numpy like data as input"
                )
            fps = fps or 4

            if _should_print_spinner():
                printer_asyncio.run_async_with_spinner(
                    printer.new_printer(),
                    "Encoding video...",
                    functools.partial(self.encode, fps=fps),
                )
            else:
                self.encode(fps=fps)

        if audio is not None:
            self._add_audio(audio)

    def _add_audio(self, audio: Audio) -> None:
        if Audio.path_is_reference(audio._path):
            raise ValueError(
                "wandb.Video cannot use a wandb.Audio that references external storage."
            )
        imageio_ffmpeg = util.get_module(
            "imageio_ffmpeg",
            required='wandb.Video requires imageio-ffmpeg to add audio. Install with "pip install wandb[media]"',
        )

        filename = os.path.join(
            MEDIA_TMP.name, runid.generate_id() + "." + self._format
        )
        cmd = [
            imageio_ffmpeg.get_ffmpeg_exe(),
            "-y",  # Overwrite the output file without asking.
            "-v",
            "error",
            # Input 0: the video.
            "-i",
            self._path,
            # Input 1: the audio.
            "-i",
            audio._path,
            # Input 2: silence that never ends.
            "-f",
            "lavfi",
            "-i",
            "anullsrc",
            # Join the audio and the silence into one stream named [a].
            "-filter_complex",
            "[1:a:0][2:a]concat=n=2:v=0:a=1[a]",
            # Keep the first video stream and [a]. This drops any audio
            # already in the video.
            "-map",
            "0:v:0",
            "-map",
            "[a]",
            # Copy the video as is and encode only the audio.
            "-c:v",
            "copy",
            "-c:a",
            "aac" if self._format == "mp4" else "libvorbis",
            # Stop at the end of the video, which cuts off longer audio.
            "-shortest",
            filename,
        ]
        result = subprocess.run(
            cmd,
            capture_output=True,
            text=True,
            stdin=subprocess.DEVNULL,
        )
        if result.returncode != 0:
            raise ValueError(f"wandb.Video failed to add audio: {result.stderr}")

        if self._is_tmp:
            os.remove(self._path)
        self._set_file(filename, is_tmp=True)

    def encode(self, fps: int = 4) -> None:
        """Encode the video data to a file.

        <!-- lazydoc-ignore -->
        """
        # import ImageSequenceClip from the appropriate MoviePy module
        mpy = util.get_module(
            "moviepy.video.io.ImageSequenceClip",
            required='wandb.Video requires moviepy when passing raw data. Install with "pip install wandb[media]"',
        )

        tensor = self._prepare_video(self.data)
        if tensor.shape[-1] == 1:
            # The encoders expect RGB frames, not a single grayscale channel.
            tensor = tensor.repeat(3, axis=-1)
        _, self._height, self._width, self._channels = tensor.shape  # type: ignore

        # encode sequence of images into gif string
        clip = mpy.ImageSequenceClip(list(tensor), fps=fps)

        filename = os.path.join(
            MEDIA_TMP.name, runid.generate_id() + "." + self._format
        )

        if self._format == "gif":
            write_gif_with_image_io(clip, filename)
        else:
            clip.write_videofile(filename, logger=None)

        self._set_file(filename, is_tmp=True)

    @classmethod
    def get_media_subdir(cls: type[Video]) -> str:
        """Get media subdirectory for video files.

        <!-- lazydoc-ignore -->
        """
        return os.path.join("media", "videos")

    def to_json(self, run_or_artifact: LocalRun | Artifact) -> dict:
        """Returns the JSON representation expected by the backend.

        <!-- lazydoc-ignore -->
        """
        json_dict = super().to_json(run_or_artifact)
        json_dict["_type"] = self._log_type

        if self._width is not None:
            json_dict["width"] = self._width
        if self._height is not None:
            json_dict["height"] = self._height

        return json_dict

    def _prepare_video(self, video: np.ndarray) -> np.ndarray:
        """This logic was mostly taken from tensorboardX."""
        np = util.get_module(
            "numpy",
            required='wandb.Video requires numpy when passing raw data. To get it, run "pip install numpy".',
        )
        if video.ndim < 4:
            raise ValueError(
                "Video must be at least 4 dimensions: time, channels, height, width"
            )
        if video.ndim == 4:
            video = video.reshape(1, *video.shape)
        b, t, c, h, w = video.shape

        if video.dtype != np.uint8:
            logging.warning("Converting video data to uint8")
            video = video.astype(np.uint8)

        def is_power2(num: int) -> bool:
            return num != 0 and ((num & (num - 1)) == 0)

        # pad to nearest power of 2, all at once
        if not is_power2(video.shape[0]):
            len_addition = int(2 ** video.shape[0].bit_length() - video.shape[0])
            video = np.concatenate(
                (video, np.zeros(shape=(len_addition, t, c, h, w))), axis=0
            )

        n_rows = 2 ** ((b.bit_length() - 1) // 2)
        n_cols = video.shape[0] // n_rows

        video = video.reshape(n_rows, n_cols, t, c, h, w)
        video = np.transpose(video, axes=(2, 0, 4, 1, 5, 3))
        video = video.reshape(t, n_rows * h, n_cols * w, c)
        return video

    @classmethod
    def seq_to_json(
        cls: type[Video],
        seq: Sequence[BatchableMedia],
        run: LocalRun,
        key: str,
        step: int | str,
    ) -> dict:
        """Convert a sequence of Video objects to a JSON representation.

        <!-- lazydoc-ignore -->
        """
        base_path = os.path.join(run.dir, cls.get_media_subdir())
        filesystem.mkdir_exists_ok(base_path)

        meta = {
            "_type": "videos",
            "count": len(seq),
            "videos": [v.to_json(run) for v in seq],
            "captions": Video.captions(seq),
        }
        return meta


class _VideoFileType(_dtypes.Type):
    name = "video-file"
    types = [Video]


_dtypes.TypeRegistry.add(_VideoFileType)
