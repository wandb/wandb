from __future__ import annotations

import functools
import logging
import os
import pathlib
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
        return format

    def __init__(
        self,
        data_or_path: str | pathlib.Path | np.ndarray | TextIO | BytesIO,
        caption: str | None = None,
        fps: int | None = None,
        format: Literal["gif", "mp4", "webm", "ogg"] | None = None,
        audio: np.ndarray | Audio | None = None,
        audio_sample_rate: int | None = None,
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
            audio: Optional audio track to incorporate when encoding raw video frames.
                Accepts a 1D array of shape `(length,)`, a 2D array/tensor of shape
                `(length, channels)` where `channels` is 1 (mono) or 2 (stereo), or a
                `wandb.Audio` instance. Not supported for `"gif"` format, file paths,
                `BytesIO` inputs, or batched videos with batch size > 1.
            audio_sample_rate: Sample rate in Hz for `audio`. Required when `audio`
                is passed as a raw array/tensor; optional when `audio` is a
                `wandb.Audio` instance.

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

        Log a numpy array with synchronized audio

        ```python
        import numpy as np
        import wandb

        with wandb.init() as run:
            fps = 24
            sample_rate = 16000
            frames = np.random.randint(
                low=0, high=256, size=(fps * 2, 3, 100, 100), dtype=np.uint8
            )
            audio = np.zeros((sample_rate * 2, 1), dtype=np.float32)
            run.log(
                {
                    "video": wandb.Video(
                        frames,
                        fps=fps,
                        format="mp4",
                        audio=audio,
                        audio_sample_rate=sample_rate,
                    )
                }
            )
        ```
        """
        super().__init__(caption=caption)

        self._width = None
        self._height = None
        self._channels = None
        self._audio_data: np.ndarray | None = None
        self._audio_path: str | None = None
        self._audio_sample_rate: int | None = None

        if isinstance(data_or_path, (BytesIO, str)) and fps:
            msg = (
                "`fps` argument does not affect the frame rate of the video "
                "when providing a file path or raw bytes."
            )
            wandb.termwarn(msg)

        if isinstance(data_or_path, (BytesIO, str, pathlib.Path)) and audio is not None:
            raise ValueError(
                "`audio` is only supported when encoding raw video data, "
                "not a file path or BytesIO object."
            )

        if audio is None and audio_sample_rate is not None:
            wandb.termwarn(
                "`audio_sample_rate` has no effect when `audio` is not provided."
            )

        if isinstance(data_or_path, BytesIO):
            self._format = self._require_format(format, "raw bytes (an io object)")
            filename = os.path.join(
                MEDIA_TMP.name, runid.generate_id() + "." + self._format
            )
            with open(filename, "wb") as f:
                f.write(data_or_path.read())
            self._set_file(filename, is_tmp=True)
        elif isinstance(data_or_path, (str, pathlib.Path)):
            data_or_path = str(data_or_path)

            _, ext = os.path.splitext(data_or_path)
            ext = ext[1:].lower()
            if ext not in Video.EXTS:
                raise ValueError(
                    "wandb.Video accepts {} formats".format(", ".join(Video.EXTS))
                )
            self._format = ext
            self._set_file(data_or_path, is_tmp=False)
            # ffprobe -v error -select_streams v:0 -show_entries stream=width,height -of csv=p=0 data_or_path
        else:
            self._format = self._require_format(format, "a numpy array")
            raw_data: Any = data_or_path
            if hasattr(raw_data, "detach"):
                raw_data = raw_data.detach()
            if hasattr(raw_data, "cpu"):
                raw_data = raw_data.cpu()
            if hasattr(raw_data, "numpy"):  # PyTorch / TF eager tensors
                self.data = raw_data.numpy()
            elif util.is_numpy_array(raw_data):
                self.data = raw_data
            else:
                raise ValueError(
                    "wandb.Video accepts a file path or numpy like data as input"
                )

            if audio is not None:
                self._validate_and_store_audio(audio, audio_sample_rate)

            fps = fps or 4

            if _should_print_spinner():
                printer_asyncio.run_async_with_spinner(
                    printer.new_printer(),
                    "Encoding video...",
                    functools.partial(self.encode, fps=fps),
                )
            else:
                self.encode(fps=fps)

    def _validate_and_store_audio(
        self,
        audio: np.ndarray | Audio,
        audio_sample_rate: int | None,
    ) -> None:
        if self._format == "gif":
            raise ValueError(
                "GIF format does not support audio; use 'mp4', 'webm', or 'ogg'."
            )

        if self.data.ndim == 5 and self.data.shape[0] > 1:
            raise ValueError(
                "`audio` is not supported for batched video arrays with batch size > 1."
            )

        if audio_sample_rate is not None and audio_sample_rate <= 0:
            raise ValueError("`audio_sample_rate` must be a positive integer.")

        if isinstance(audio, Audio):
            if audio._path is None or audio.path_is_reference(audio._path):
                raise ValueError(
                    "wandb.Video cannot embed a remote or unset wandb.Audio reference."
                )
            self._audio_path = audio._path
            self._audio_sample_rate = audio_sample_rate or audio._sample_rate
            return

        raw_audio: Any = audio
        if hasattr(raw_audio, "detach"):
            raw_audio = raw_audio.detach()
        if hasattr(raw_audio, "cpu"):
            raw_audio = raw_audio.cpu()
        if hasattr(raw_audio, "numpy"):
            raw_audio = raw_audio.numpy()

        if not util.is_numpy_array(raw_audio):
            raise ValueError(
                "`audio` must be a numpy array, tensor, or wandb.Audio object."
            )

        if audio_sample_rate is None:
            raise ValueError(
                "`audio_sample_rate` is required when passing raw audio data."
            )

        if raw_audio.ndim not in (1, 2):
            raise ValueError(
                "Audio array must be 1D (length,) or 2D (length, channels) "
                "with 1 or 2 channels."
            )
        if raw_audio.ndim == 2 and raw_audio.shape[1] not in (1, 2):
            raise ValueError(
                "Audio array must have 1 (mono) or 2 (stereo) channels "
                "in its second dimension."
            )
        if raw_audio.shape[0] == 0:
            raise ValueError("Audio array must not be empty.")

        self._audio_data = raw_audio
        self._audio_sample_rate = audio_sample_rate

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
        _, self._height, self._width, self._channels = tensor.shape  # type: ignore

        clip = mpy.ImageSequenceClip(list(tensor), fps=fps)
        audio_clip = None
        tmp_wav_path: str | None = None
        temp_audiofile: str | None = None

        filename = os.path.join(
            MEDIA_TMP.name, runid.generate_id() + "." + self._format
        )

        try:
            if self._format == "gif":
                write_gif_with_image_io(clip, filename)
            elif self._audio_data is not None or self._audio_path is not None:
                if self._audio_data is not None:
                    soundfile = util.get_module(
                        "soundfile",
                        required=(
                            "Encoding video with raw audio requires the soundfile package. "
                            'Install with "pip install wandb[media]" or "pip install soundfile".'
                        ),
                    )
                    tmp_wav_path = os.path.join(
                        MEDIA_TMP.name, runid.generate_id() + ".wav"
                    )
                    soundfile.write(
                        tmp_wav_path, self._audio_data, self._audio_sample_rate
                    )
                    audio_source_path = tmp_wav_path
                else:
                    audio_source_path = self._audio_path

                mpy_audio = util.get_module(
                    "moviepy.audio.io.AudioFileClip",
                    required='wandb.Video requires moviepy when passing raw data. Install with "pip install wandb[media]"',
                )
                audio_clip = mpy_audio.AudioFileClip(audio_source_path)

                if audio_clip.duration > clip.duration:
                    audio_clip = (
                        audio_clip.subclipped(0, clip.duration)
                        if hasattr(audio_clip, "subclipped")
                        else audio_clip.subclip(0, clip.duration)
                    )

                clip = (
                    clip.with_audio(audio_clip)
                    if hasattr(clip, "with_audio")
                    else clip.set_audio(audio_clip)
                )

                if self._format in ("webm", "ogg"):
                    audio_codec = "libvorbis"
                    temp_audio_ext = "ogg"
                else:
                    audio_codec = "aac"
                    temp_audio_ext = "m4a"

                temp_audiofile = os.path.join(
                    MEDIA_TMP.name,
                    f"{runid.generate_id()}_tmp_audio.{temp_audio_ext}",
                )

                write_kwargs: dict[str, Any] = {
                    "logger": None,
                    "audio_codec": audio_codec,
                    "temp_audiofile": temp_audiofile,
                }
                if self._audio_sample_rate is not None:
                    write_kwargs["audio_fps"] = self._audio_sample_rate

                clip.write_videofile(filename, **write_kwargs)
            else:
                clip.write_videofile(filename, logger=None)
        finally:
            if audio_clip is not None:
                audio_clip.close()
            clip.close()
            for tmp_path in (tmp_wav_path, temp_audiofile):
                if tmp_path is not None and os.path.exists(tmp_path):
                    os.remove(tmp_path)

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
