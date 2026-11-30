import io
import os
import platform
from pathlib import Path
from unittest import mock

import matplotlib
import matplotlib.pyplot as plt
import numpy as np
import pandas as pd
import pytest
import rdkit.Chem
import responses
import torch
import wandb
from bokeh.plotting import figure
from PIL import Image
from wandb import data_types, env
from wandb.sdk.data_types import _dtypes
from wandb.sdk.data_types import utils as data_types_utils
from wandb.sdk.data_types.base_types.media import _numpy_arrays_to_lists
from wandb.sdk.data_types.helper_types.image_mask import ImageMask
from wandb.sdk.wandb_settings import Settings

# Render off-screen so that the tests do not need a display.
matplotlib.use("Agg")


def subdict(d, expected_dict):
    """Return a new dict with only the items from `d` whose keys occur in `expected_dict`."""
    return {k: v for k, v in d.items() if k in expected_dict}


def matplotlib_multiple_axes_figures(total_plot_count=3, data=(1, 2, 3)):
    """Create a figure containing up to `total_plot_count` axes.

    Optionally adds `data` to each axes in a permutation-style loop.
    """
    for num_plots in range(1, total_plot_count + 1):
        for permutation in range(2**num_plots):
            has_data = [permutation & (1 << i) > 0 for i in range(num_plots)]
            fig, ax = plt.subplots(num_plots)
            if num_plots == 1:
                if has_data[0]:
                    ax.plot(data)
            else:
                for plot_id in range(num_plots):
                    if has_data[plot_id]:
                        ax[plot_id].plot(data)
            yield fig
            plt.close()


def matplotlib_with_image():
    """Create a matplotlib figure with an image."""
    fig, ax = plt.subplots(3)
    ax[0].plot([1, 2, 3])
    ax[1].imshow(np.random.rand(200, 200, 3))
    ax[2].plot([1, 2, 3])
    return fig


def matplotlib_without_image():
    """Create a matplotlib figure without an image."""
    fig, ax = plt.subplots(2)
    ax[0].plot([1, 2, 3])
    ax[1].plot([1, 2, 3])
    return fig


###############################################################################
# Test wandb.Histogram
###############################################################################


def test_raw_data():
    data = np.random.randint(255, size=(1000))

    wbhist = wandb.Histogram(data)
    assert len(wbhist.histogram) == 64


def test_np_histogram():
    data = np.random.randint(255, size=(1000))
    wbhist = wandb.Histogram(np_histogram=np.histogram(data))
    assert len(wbhist.histogram) == 10


def test_manual_histogram():
    wbhist = wandb.Histogram(
        np_histogram=(
            [1, 2, 4],
            [3, 10, 20, 0],
        )
    )
    assert len(wbhist.histogram) == 3


def test_invalid_histogram():
    with pytest.raises(ValueError):
        wandb.Histogram(
            np_histogram=(
                [1, 2, 3],
                [1],
            )
        )


###############################################################################
# Test wandb.Image
###############################################################################


@pytest.fixture
def image():
    yield np.zeros((28, 28))


@pytest.fixture
def full_box():
    yield {
        "position": {
            "middle": (0.5, 0.5),
            "width": 0.1,
            "height": 0.2,
        },
        "class_id": 2,
        "box_caption": "This is a big car",
        "scores": {"acc": 0.3},
    }


@pytest.fixture
def dissoc():
    # Helper function return a new dictionary with the key removed
    def dissoc_fn(d, key):
        new_d = d.copy()
        new_d.pop(key)
        return new_d

    yield dissoc_fn


@pytest.fixture
def standard_mask():
    yield {
        "mask_data": np.array(
            [
                [1, 2, 2, 2],
                [2, 3, 3, 4],
                [4, 4, 4, 4],
                [4, 4, 4, 2],
            ]
        ),
        "class_labels": {
            1: "car",
            2: "pedestrian",
            3: "tractor",
            4: "cthululu",
        },
    }


def test_captions(
    image,
):
    wbone = wandb.Image(image, caption="Cool")
    wbtwo = wandb.Image(image, caption="Nice")
    assert wandb.Image.all_captions([wbone, wbtwo]) == ["Cool", "Nice"]


def test_bind_image(
    mock_run,
    image,
):
    wb_image = wandb.Image(image)
    wb_image.bind_to_run(mock_run(), "stuff", 10)
    assert wb_image.is_bound()


def test_image_accepts_other_images():
    image_a = wandb.Image(np.random.random((300, 300, 3)))
    image_b = wandb.Image(image_a)
    assert image_a == image_b


def test_image_accepts_bounding_boxes(
    mock_run,
    image,
    full_box,
):
    run = mock_run()
    img = wandb.Image(
        image,
        boxes={
            "predictions": {
                "box_data": [full_box],
            },
        },
    )
    img.bind_to_run(run, "images", 0)
    img_json = img.to_json(run)
    path = img_json["boxes"]["predictions"]["path"]
    assert os.path.exists(os.path.join(run.dir, path))


def test_image_accepts_bounding_boxes_optional_args(
    mock_run,
    image,
    full_box,
    dissoc,
):
    optional_keys = ["box_caption", "scores"]

    boxes_with_removed_optional_args = [dissoc(full_box, k) for k in optional_keys]

    img = data_types.Image(
        image,
        boxes={
            "predictions": {
                "box_data": boxes_with_removed_optional_args,
            },
        },
    )
    run = mock_run()
    img.bind_to_run(run, "images", 0)
    img_json = img.to_json(run)
    path = img_json["boxes"]["predictions"]["path"]
    assert os.path.exists(os.path.join(run.dir, path))


def test_image_accepts_masks(
    mock_run,
    image,
    standard_mask,
):
    img = wandb.Image(
        image,
        masks={
            "overlay": standard_mask,
        },
    )
    run = mock_run()
    img.bind_to_run(run, "images", 0)
    img_json = img.to_json(run)
    path = img_json["masks"]["overlay"]["path"]
    assert os.path.exists(os.path.join(run.dir, path))


def test_image_accepts_masks_without_class_labels(
    mock_run,
    image,
    dissoc,
    standard_mask,
):
    img = wandb.Image(
        image,
        masks={
            "overlay": dissoc(standard_mask, "class_labels"),
        },
    )
    run = mock_run()
    img.bind_to_run(run, "images", 0)
    img_json = img.to_json(run)
    path = img_json["masks"]["overlay"]["path"]
    assert os.path.exists(os.path.join(run.dir, path))


def test_image_box_type_schema_carries_per_box_class_maps(image):
    """``_ImageFileType.box_class_maps`` carries per-box ``class_labels`` so
    the frontend can render distinct legends per box-set even when IDs collide.
    """
    img = wandb.Image(
        image,
        boxes={
            "box_set_1": {
                "box_data": [
                    {
                        "position": {
                            "minX": 0.1,
                            "maxX": 0.2,
                            "minY": 0.1,
                            "maxY": 0.2,
                        },
                        "class_id": 1,
                    }
                ],
                "class_labels": {1: "Box Label A"},
            },
            "box_set_2": {
                "box_data": [
                    {
                        "position": {
                            "minX": 0.3,
                            "maxX": 0.4,
                            "minY": 0.3,
                            "maxY": 0.4,
                        },
                        "class_id": 1,
                    }
                ],
                "class_labels": {1: "Different Box Label"},
            },
        },
    )
    img_type = _dtypes.TypeRegistry.type_of(img)
    box_class_maps = img_type.params["box_class_maps"]._params["val"]
    assert box_class_maps["box_set_1"] == {"1": "Box Label A"}
    assert box_class_maps["box_set_2"] == {"1": "Different Box Label"}


def test_image_mask_type_schema_carries_per_mask_class_maps(image):
    """``_ImageFileType`` exposes per-mask class labels so a Table's
    column_types schema carries them, separate from the merged ``class_map``."""
    img = wandb.Image(
        image,
        masks={
            "ground_truth": {
                "mask_data": np.array([[1, 2], [2, 1]]),
                "class_labels": {1: "Ignored", 2: "Text"},
            },
            "predictions": {
                "mask_data": np.array([[1, 2], [3, 1]]),
                "class_labels": {1: "Incorrect", 2: "Correct", 3: "FP"},
            },
        },
    )
    img_type = _dtypes.TypeRegistry.type_of(img)
    mask_class_maps = img_type.params["mask_class_maps"]._params["val"]
    assert mask_class_maps["ground_truth"] == {"1": "Ignored", "2": "Text"}
    assert mask_class_maps["predictions"] == {
        "1": "Incorrect",
        "2": "Correct",
        "3": "FP",
    }


def test_image_seq_to_json(
    mock_run,
    image,
):
    run = mock_run()
    wb_image = wandb.Image(image)
    wb_image.bind_to_run(run, "test", 0, 0)
    _ = wandb.Image.seq_to_json([wb_image], run, "test", 0)
    assert os.path.exists(os.path.join(run.dir, "media", "images", "test_0_0.png"))


def test_max_images(mock_run):
    run = mock_run()
    large_image = np.random.randint(255, size=(10, 10))
    large_list = [wandb.Image(large_image)] * 200
    large_list[0].bind_to_run(run, "test2", 0, 0)
    meta = wandb.Image.seq_to_json(
        data_types_utils._prune_max_seq(large_list),
        run,
        "test2",
        0,
    )
    expected = {
        "_type": "images/separated",
        "count": data_types.Image.MAX_ITEMS,
        "height": 10,
        "width": 10,
    }
    path = os.path.join(run.dir, "media/images/test2_0_0.png")
    assert subdict(meta, expected) == expected
    assert os.path.exists(path)


@pytest.fixture
def mock_reference_get_responses():
    with responses.RequestsMock() as rsps:
        yield rsps


@pytest.mark.skipif(
    platform.system() == "Windows", reason="Windows doesn't support symlinks"
)
def test_image_refs(mock_reference_get_responses):
    mock_reference_get_responses.add(
        method="GET",
        url="http://nonexistent/puppy.jpg",
        body=b"test",
        headers={"etag": "testEtag", "content-length": "200"},
    )
    image_obj = wandb.Image("http://nonexistent/puppy.jpg")
    art = wandb.Artifact("image_ref_test", "images")
    art.add(image_obj, "image_ref")
    image_expected = {
        "path": str(Path("media/images/75c13e5a637fb8052da9/puppy.jpg")),
        "sha256": "75c13e5a637fb8052da99792fca8323c06b138966cd30482e84d62c83adc01ee",
        "_type": "image-file",
        "format": "jpg",
    }
    manifest_expected = {
        "image_ref.image-file.json": {
            "digest": "SZvdv5ouAEq2DEOgVBwOog==",
            "size": 173,
        },
        str(Path("media/images/75c13e5a637fb8052da9/puppy.jpg")): {
            "digest": "testEtag",
            "ref": "http://nonexistent/puppy.jpg",
            "extra": {"etag": "testEtag"},
            "size": 200,
        },
    }
    assert subdict(image_obj.to_json(art), image_expected) == image_expected
    assert (
        subdict(art.manifest.to_manifest_json()["contents"], manifest_expected)
        == manifest_expected
    )


def test_guess_mode():
    image = np.random.randint(255, size=(28, 28, 3))
    wbimg = wandb.Image(image)
    assert wbimg.image.mode == "RGB"


def test_pil():
    pil = Image.new("L", (28, 28))
    img = wandb.Image(pil)
    assert list(img.image.getdata()) == list(pil.getdata())


def test_matplotlib_image():
    plt.plot([1, 2, 2, 4])
    img = wandb.Image(plt)
    assert img.image.width == 640


def test_matplotlib_image_with_multiple_axes():
    """Test multiple axis pyplot or figure references.

    Ensure that wandb.Image constructor accepts a pyplot or figure reference when the
    figure has multiple axes. Importantly, there is no requirement that any of the axes
    have plotted data.
    """
    for fig in matplotlib_multiple_axes_figures():
        wandb.Image(fig)  # this should not error.

    for _ in matplotlib_multiple_axes_figures():
        wandb.Image(plt)  # this should not error.


def test_image_from_matplotlib_with_image():
    """Ensure that wandb.Image constructor supports a pyplot when an image is passed."""
    # try the figure version
    fig = matplotlib_with_image()
    wandb.Image(fig)  # this should not error.
    plt.close()

    # try the plt version
    fig = matplotlib_with_image()
    wandb.Image(plt)  # this should not error.
    plt.close()


@pytest.mark.skipif(
    platform.system() != "Windows", reason="Failure case is only happening on Windows"
)
def test_fail_to_make_file(
    mock_run,
    image,
):
    with pytest.raises(
        ValueError,
        match="is invalid. Please remove invalid filename characters",
    ):
        wb_image = wandb.Image(image)
        wb_image.bind_to_run(mock_run(), "my key: an identifier", 0)


def test_image_bounding_boxes_with_pytorch_tensors():
    image = np.random.randint(255, size=(4, 4, 3))
    boxes = [
        {
            "position": {
                "middle": torch.from_numpy(np.array([1, 1])),
                "width": 1,
                "height": 1,
            },
            "domain": "pixel",
            "class_id": 1,
        },
    ]

    wandb.Image(image, boxes={"predictions": {"box_data": boxes}})


def test_image_masks_with_pytorch_tensors():
    image = np.random.randint(255, size=(4, 4, 3))
    mask = torch.from_numpy(np.array([[1, 0], [0, 1]]))

    wandb.Image(image, masks={"predictions": {"mask_data": mask}})


@pytest.mark.parametrize("dtype", [np.int32, np.float32, np.float64])
def test_image_mask_rejects_out_of_range_values(dtype):
    mask = np.array([[0, 300], [1000, 1]], dtype=dtype)

    with pytest.raises(TypeError, match="between 0 and 255"):
        ImageMask({"mask_data": mask}, key="predictions")


@pytest.mark.parametrize("dtype", [np.uint8, np.int32, np.float32, np.float64])
def test_image_mask_accepts_in_range_values(dtype):
    mask = np.array([[0, 1], [200, 255]], dtype=dtype)

    image_mask = ImageMask({"mask_data": mask}, key="predictions")

    assert np.array_equal(np.array(Image.open(image_mask._path)), mask.astype(np.uint8))


def test_image_numpy_pytorch_equal():
    img = np.random.randint(0, 256, size=[4, 4, 3]).astype(np.uint8)
    torch_img = torch.from_numpy(img.transpose(2, 0, 1))

    wb_image = wandb.Image(img)
    wb_image_torch = wandb.Image(torch_img)

    assert np.all(np.array(wb_image.image) == np.array(wb_image_torch.image))


################################################################################
# Test wandb.Audio
################################################################################


def test_audio_sample_rates():
    audio1 = np.random.uniform(-1, 1, 44100)
    audio2 = np.random.uniform(-1, 1, 88200)
    wbaudio1 = wandb.Audio(audio1, sample_rate=44100)
    wbaudio2 = wandb.Audio(audio2, sample_rate=88200)
    assert wandb.Audio.sample_rates([wbaudio1, wbaudio2]) == [44100, 88200]
    # test with missing sample rate
    with pytest.raises(ValueError):
        wandb.Audio(audio1)


def test_audio_durations():
    audio1 = np.random.uniform(-1, 1, 44100)
    audio2 = np.random.uniform(-1, 1, 88200)
    wbaudio1 = wandb.Audio(audio1, sample_rate=44100)
    wbaudio2 = wandb.Audio(audio2, sample_rate=44100)
    assert wandb.Audio.durations([wbaudio1, wbaudio2]) == [1.0, 2.0]


def test_audio_captions():
    audio = np.random.uniform(-1, 1, 44100)
    sample_rate = 44100
    caption1 = "This is what a dog sounds like"
    caption2 = "This is what a chicken sounds like"
    # test with all captions
    wbaudio1 = wandb.Audio(audio, sample_rate=sample_rate, caption=caption1)
    wbaudio2 = wandb.Audio(audio, sample_rate=sample_rate, caption=caption2)
    assert wandb.Audio.captions([wbaudio1, wbaudio2]) == [caption1, caption2]
    # test with no captions
    wbaudio3 = wandb.Audio(audio, sample_rate=sample_rate)
    wbaudio4 = wandb.Audio(audio, sample_rate=sample_rate)
    assert wandb.Audio.captions([wbaudio3, wbaudio4]) is False
    # test with some captions
    wbaudio5 = wandb.Audio(audio, sample_rate=sample_rate)
    wbaudio6 = wandb.Audio(audio, sample_rate=sample_rate, caption=caption2)
    assert wandb.Audio.captions([wbaudio5, wbaudio6]) == ["", caption2]


def test_audio_to_json(mock_run):
    run = mock_run()
    audio = np.zeros(44100)
    audio_obj = wandb.Audio(audio, sample_rate=44100)
    audio_obj.bind_to_run(run, "test", 0)
    meta = wandb.Audio.seq_to_json([audio_obj], run, "test", 0)
    assert os.path.exists(os.path.join(run.dir, meta["audio"][0]["path"]))

    meta_expected = {
        "_type": "audio",
        "count": 1,
        "sampleRates": [44100],
        "durations": [1.0],
    }
    assert subdict(meta, meta_expected) == meta_expected

    audio_expected = {
        "_type": "audio-file",
        "size": 88244,
    }
    assert subdict(meta["audio"][0], audio_expected) == audio_expected


def test_audio_refs():
    audio_obj = wandb.Audio(
        "https://wandb-artifacts-refs-public-test.s3-us-west-2.amazonaws.com/StarWars3.wav"
    )
    art = wandb.Artifact("audio_ref_test", "dataset")
    art.add(audio_obj, "audio_ref")

    audio_expected = {
        "_type": "audio-file",
    }
    assert subdict(audio_obj.to_json(art), audio_expected) == audio_expected


################################################################################
# Test wandb.Plotly
################################################################################


def test_matplotlib_plotly_with_multiple_axes():
    """Test creating a wandb.Plotly object from a matplotlib figure with multiple axes.

    Ensures that wandb.Plotly constructor can accept a plotly figure reference in which
    the figure has multiple axes. Importantly, there is no requirement that any of the
    axes have plotted data.
    """
    for fig in matplotlib_multiple_axes_figures():
        wandb.Plotly(fig)  # this should not error.

    for _ in matplotlib_multiple_axes_figures():
        wandb.Plotly(plt)  # this should not error.


def test_plotly_from_matplotlib_with_image():
    """Test erroring when a pyplot with image is passed to wandb.Plotly."""
    # try the figure version
    fig = matplotlib_with_image()
    with pytest.raises(ValueError):
        wandb.Plotly(fig)
    plt.close()

    # try the plt version
    fig = matplotlib_with_image()
    with pytest.raises(ValueError):
        wandb.Plotly(plt)
    plt.close()


def test_make_plot_media_from_matplotlib_without_image():
    """Test creating a plotly object from a matplotlib figure without an image.

    Ensures that wand.Plotly.make_plot_media() returns a Plotly object when there is no
    image.
    """
    fig = matplotlib_without_image()
    assert type(wandb.Plotly.make_plot_media(fig)) is wandb.Plotly
    plt.close()

    fig = matplotlib_without_image()
    assert type(wandb.Plotly.make_plot_media(plt)) is wandb.Plotly
    plt.close()


def test_make_plot_media_from_matplotlib_with_image():
    """Test getting an image out of a matplotlib figure.

    Ensures that wand.Plotly.make_plot_media() returns an Image object when there is an
    image in the matplotlib figure.
    """
    fig = matplotlib_with_image()
    assert type(wandb.Plotly.make_plot_media(fig)) is wandb.Image
    plt.close()

    fig = matplotlib_with_image()
    assert type(wandb.Plotly.make_plot_media(plt)) is wandb.Image
    plt.close()


################################################################################
# Test wandb.Bokeh
################################################################################


@pytest.fixture
def bokeh_plot():
    def bokeh_plot_fn():
        # from https://docs.bokeh.org/en/latest/docs/user_guide/quickstart.html
        # prepare some data
        x = [1, 2, 3, 4, 5]
        y = [6, 7, 2, 4, 5]

        # create a new plot with a title and axis labels
        p = figure(title="simple line example", x_axis_label="x", y_axis_label="y")

        # add a line renderer with legend and line thickness
        p.line(x, y, legend_label="Temp.", line_width=2)

        return p

    yield bokeh_plot_fn


def test_create_bokeh_plot(
    mock_run,
    bokeh_plot,
):
    """Ensure that wandb.Bokeh constructor accepts a bokeh plot."""
    bp = bokeh_plot()
    bp = wandb.data_types.Bokeh(bp)
    bp.bind_to_run(mock_run(), "bokeh", 0)


################################################################################
# Test wandb.Video
################################################################################


def test_video_numpy_gif(mock_run):
    run = mock_run()
    video = np.random.randint(255, size=(10, 3, 28, 28))
    vid = wandb.Video(video, format="gif")
    vid.bind_to_run(run, "videos", 0)
    assert vid.to_json(run)["path"].endswith(".gif")


def test_video_numpy_mp4(mock_run):
    run = mock_run()
    video = np.random.randint(255, size=(10, 3, 28, 28))
    vid = wandb.Video(video, format="mp4")
    vid.bind_to_run(run, "videos", 0)
    assert vid.to_json(run)["path"].endswith(".mp4")


def test_video_numpy_multi(mock_run):
    run = mock_run()
    video = np.random.random(size=(2, 10, 3, 28, 28))
    vid = wandb.Video(video, format="gif")
    vid.bind_to_run(run, "videos", 0)
    assert vid.to_json(run)["path"].endswith(".gif")


def test_video_numpy_invalid():
    video = np.random.random(size=(3, 28, 28))
    with pytest.raises(ValueError):
        wandb.Video(video, format="gif")


def test_video_path(mock_run):
    run = mock_run()
    with open("video.mp4", "w") as f:
        f.write("00000")
    vid = wandb.Video("video.mp4")
    vid.bind_to_run(run, "videos", 0)
    assert vid.to_json(run)["path"].endswith(".mp4")


def test_video_path_invalid():
    with open("video.avi", "w") as f:
        f.write("00000")
    with pytest.raises(ValueError):
        wandb.Video("video.avi")


def test_video_path_ignores_explicit_format(mock_run):
    run = mock_run()
    with open("video.mp4", "w") as f:
        f.write("00000")
    vid = wandb.Video("video.mp4", format="webm")
    vid.bind_to_run(run, "videos", 0)
    assert vid._format == "mp4"
    assert vid.to_json(run)["path"].endswith(".mp4")


@pytest.mark.parametrize(
    "data_or_path",
    [
        np.random.randint(255, size=(10, 3, 28, 28)),
        io.BytesIO(b"00000"),
    ],
    ids=["numpy", "bytesio"],
)
def test_video_requires_format(data_or_path):
    with pytest.raises(ValueError, match="requires a `format` argument"):
        wandb.Video(data_or_path)


def test_video_encodes_with_spinner__displays_by_default(monkeypatch):
    mock_run_async_with_spinner = mock.MagicMock()
    monkeypatch.setattr(
        wandb.sdk.lib.printer_asyncio,
        "run_async_with_spinner",
        mock_run_async_with_spinner,
    )
    frames = np.random.randint(255, size=(1, 1, 1, 1))

    wandb.Video(frames, format="mp4")

    assert mock_run_async_with_spinner.call_count == 1


@pytest.mark.parametrize(
    "silent_setting, quiet_setting, expected_calls",
    [
        (True, False, 0),
        (False, True, 0),
        (False, False, 1),
    ],
)
def test_video_encodes_with_spinner__controlled_by_settings(
    monkeypatch,
    silent_setting,
    quiet_setting,
    expected_calls,
):
    wandb.setup(
        settings=Settings(
            quiet=quiet_setting,
            silent=silent_setting,
        )
    )

    mock_run_async_with_spinner = mock.MagicMock()
    monkeypatch.setattr(
        wandb.sdk.lib.printer_asyncio,
        "run_async_with_spinner",
        mock_run_async_with_spinner,
    )
    frames = np.random.randint(255, size=(1, 1, 1, 1))

    wandb.Video(frames, format="mp4")

    assert mock_run_async_with_spinner.call_count == expected_calls


@pytest.mark.parametrize(
    "env_var, env_value, expected_calls",
    [
        (env.QUIET, "true", 0),
        (env.SILENT, "true", 0),
        (env.QUIET, "false", 1),
        (env.SILENT, "false", 1),
    ],
)
def test_video_encodes_with_spinner__controlled_by_env_vars(
    monkeypatch,
    env_var,
    env_value,
    expected_calls,
):
    if env_var is not None:
        monkeypatch.setenv(env_var, env_value)

    mock_run_async_with_spinner = mock.MagicMock()
    monkeypatch.setattr(
        wandb.sdk.lib.printer_asyncio,
        "run_async_with_spinner",
        mock_run_async_with_spinner,
    )
    frames = np.random.randint(255, size=(1, 1, 1, 1))

    wandb.Video(frames, format="mp4")

    assert mock_run_async_with_spinner.call_count == expected_calls


@pytest.mark.parametrize("video_format", ["mp4", "webm", "ogg"])
@pytest.mark.parametrize(
    "audio_shape",
    [
        (32000,),
        (32000, 1),
        (32000, 2),
    ],
    ids=["mono_1d", "mono_2d", "stereo_2d"],
)
def test_video_numpy_with_audio(mock_run, video_format, audio_shape):
    from moviepy.video.io.VideoFileClip import VideoFileClip

    run = mock_run()
    fps = 4
    sample_rate = 16000
    frames = np.random.randint(0, 256, size=(fps * 2, 3, 32, 32), dtype=np.uint8)
    t = np.linspace(0, 2, 32000, endpoint=False, dtype=np.float32)
    tone = 0.5 * np.sin(2 * np.pi * 440 * t)
    if len(audio_shape) == 1:
        audio = tone
    elif audio_shape[1] == 1:
        audio = tone[:, np.newaxis]
    else:
        audio = np.stack([tone, tone], axis=1)

    cwd_before = set(os.listdir("."))
    vid = wandb.Video(
        frames,
        fps=fps,
        format=video_format,
        audio=audio,
        audio_sample_rate=sample_rate,
    )
    assert set(os.listdir(".")) == cwd_before

    vid.bind_to_run(run, "videos", 0)
    meta = vid.to_json(run)
    assert meta["path"].endswith(f".{video_format}")

    saved_path = os.path.join(run.dir, meta["path"])
    clip = VideoFileClip(saved_path)
    try:
        assert clip.audio is not None
        assert clip.duration == pytest.approx(2.0, abs=0.15)
    finally:
        clip.close()


def test_video_numpy_with_wandb_audio(mock_run):
    from moviepy.video.io.VideoFileClip import VideoFileClip

    run = mock_run()
    fps = 4
    sample_rate = 16000
    frames = np.random.randint(0, 256, size=(fps * 2, 3, 32, 32), dtype=np.uint8)
    audio_arr = np.zeros((sample_rate * 2, 1), dtype=np.float32)
    wb_audio = wandb.Audio(audio_arr, sample_rate=sample_rate)

    vid = wandb.Video(frames, fps=fps, format="mp4", audio=wb_audio)
    vid.bind_to_run(run, "videos", 0)
    saved_path = os.path.join(run.dir, vid.to_json(run)["path"])

    clip = VideoFileClip(saved_path)
    try:
        assert clip.audio is not None
        assert clip.duration == pytest.approx(2.0, abs=0.15)
    finally:
        clip.close()


def test_video_audio_trims_longer_audio(mock_run):
    from moviepy.video.io.VideoFileClip import VideoFileClip

    run = mock_run()
    fps = 4
    sample_rate = 16000
    frames = np.random.randint(0, 256, size=(fps * 1, 3, 32, 32), dtype=np.uint8)
    audio_arr = np.zeros((sample_rate * 3, 1), dtype=np.float32)

    vid = wandb.Video(
        frames, fps=fps, format="mp4", audio=audio_arr, audio_sample_rate=sample_rate
    )
    vid.bind_to_run(run, "videos", 0)
    saved_path = os.path.join(run.dir, vid.to_json(run)["path"])

    clip = VideoFileClip(saved_path)
    try:
        assert clip.audio is not None
        assert clip.duration == pytest.approx(1.0, abs=0.15)
    finally:
        clip.close()


def test_video_batch_size_one_with_audio(mock_run):
    from moviepy.video.io.VideoFileClip import VideoFileClip

    run = mock_run()
    fps = 4
    sample_rate = 16000
    frames = np.random.randint(0, 256, size=(1, fps, 3, 32, 32), dtype=np.uint8)
    audio_arr = np.zeros((sample_rate, 1), dtype=np.float32)

    vid = wandb.Video(
        frames, fps=fps, format="mp4", audio=audio_arr, audio_sample_rate=sample_rate
    )
    vid.bind_to_run(run, "videos", 0)
    saved_path = os.path.join(run.dir, vid.to_json(run)["path"])

    clip = VideoFileClip(saved_path)
    try:
        assert clip.audio is not None
    finally:
        clip.close()


def test_video_numpy_with_float16_audio(mock_run):
    from moviepy.video.io.VideoFileClip import VideoFileClip

    run = mock_run()
    fps = 4
    sample_rate = 16000
    frames = np.random.randint(0, 256, size=(fps, 3, 32, 32), dtype=np.uint8)
    audio_arr = np.zeros((sample_rate, 1), dtype=np.float16)

    vid = wandb.Video(
        frames, fps=fps, format="mp4", audio=audio_arr, audio_sample_rate=sample_rate
    )
    vid.bind_to_run(run, "videos", 0)
    saved_path = os.path.join(run.dir, vid.to_json(run)["path"])

    clip = VideoFileClip(saved_path)
    try:
        assert clip.audio is not None
    finally:
        clip.close()


def test_video_audio_validation_errors():
    frames = np.random.randint(0, 256, size=(4, 3, 32, 32), dtype=np.uint8)
    audio = np.zeros((16000, 1), dtype=np.float32)

    with pytest.raises(ValueError, match="GIF format does not support audio"):
        wandb.Video(frames, fps=4, format="gif", audio=audio, audio_sample_rate=16000)

    with pytest.raises(ValueError, match="audio_sample_rate.*required"):
        wandb.Video(frames, fps=4, format="mp4", audio=audio)

    with pytest.raises(ValueError, match="audio_sample_rate.*positive"):
        wandb.Video(frames, fps=4, format="mp4", audio=audio, audio_sample_rate=0)

    with pytest.raises(ValueError, match="1D .* or 2D"):
        wandb.Video(
            frames,
            fps=4,
            format="mp4",
            audio=np.zeros((2, 16000, 1), dtype=np.float32),
            audio_sample_rate=16000,
        )

    with pytest.raises(ValueError, match="1 \\(mono\\) or 2 \\(stereo\\)"):
        wandb.Video(
            frames,
            fps=4,
            format="mp4",
            audio=np.zeros((16000, 3), dtype=np.float32),
            audio_sample_rate=16000,
        )

    with pytest.raises(ValueError, match="must not be empty"):
        wandb.Video(
            frames,
            fps=4,
            format="mp4",
            audio=np.zeros((0, 1), dtype=np.float32),
            audio_sample_rate=16000,
        )

    batched_frames = np.random.randint(0, 256, size=(2, 4, 3, 32, 32), dtype=np.uint8)
    with pytest.raises(ValueError, match="batch size > 1"):
        wandb.Video(
            batched_frames, fps=4, format="mp4", audio=audio, audio_sample_rate=16000
        )

    with pytest.raises(ValueError, match="only supported when encoding raw video"):
        wandb.Video(
            io.BytesIO(b"00000"), format="mp4", audio=audio, audio_sample_rate=16000
        )

    with open("video_with_audio_err.mp4", "w") as f:
        f.write("00000")
    with pytest.raises(ValueError, match="only supported when encoding raw video"):
        wandb.Video("video_with_audio_err.mp4", audio=audio, audio_sample_rate=16000)

    ref_audio = wandb.Audio(
        "https://wandb-artifacts-refs-public-test.s3-us-west-2.amazonaws.com/StarWars3.wav"
    )
    with pytest.raises(ValueError, match="remote or unset wandb.Audio"):
        wandb.Video(frames, fps=4, format="mp4", audio=ref_audio)


################################################################################
# Test wandb.Molecule
################################################################################


def test_molecule(mock_run):
    run = mock_run()
    with open("test.pdb", "w") as f:
        f.write("00000")
    mol = wandb.Molecule("test.pdb")
    mol.bind_to_run(run, "rad", "summary")
    wandb.Molecule.seq_to_json([mol], run, "rad", "summary")

    assert os.path.exists(mol._path)


def test_molecule_file(mock_run):
    run = mock_run()
    with open("test.pdb", "w") as f:
        f.write("00000")
    mol = wandb.Molecule(open("test.pdb"))
    mol.bind_to_run(run, "rad", "summary")
    wandb.Molecule.seq_to_json([mol], run, "rad", "summary")

    assert os.path.exists(mol._path)


def test_molecule_from_smiles(mock_run):
    """Ensure that wandb.Molecule.from_smiles supports valid SMILES molecule string representations."""
    run = mock_run()
    mol = wandb.Molecule.from_smiles("CC(=O)Nc1ccc(O)cc1")
    mol.bind_to_run(run, "rad", "summary")
    wandb.Molecule.seq_to_json([mol], run, "rad", "summary")

    assert os.path.exists(mol._path)


def test_molecule_from_invalid_smiles():
    """Ensure that wandb.Molecule.from_smiles errs if passed an invalid SMILES string."""
    with pytest.raises(ValueError):
        wandb.Molecule.from_smiles("TEST")


def test_molecule_from_rdkit_mol_object(mock_run):
    """Ensure that wandb.Molecule.from_rdkit supports rdkit.Chem.rdchem.Mol objects."""
    run = mock_run()
    mol = wandb.Molecule.from_rdkit(rdkit.Chem.MolFromSmiles("CC(=O)Nc1ccc(O)cc1"))
    mol.bind_to_run(run, "rad", "summary")
    wandb.Molecule.seq_to_json([mol], run, "rad", "summary")

    assert os.path.exists(mol._path)


def test_molecule_from_rdkit_mol_file(mock_run):
    """Ensure that wandb.Molecule.from_rdkit supports .mol files."""
    run = mock_run()
    substance = rdkit.Chem.MolFromSmiles("CC(=O)Nc1ccc(O)cc1")
    mol_file_name = "test.mol"
    rdkit.Chem.rdmolfiles.MolToMolFile(substance, mol_file_name)
    mol = wandb.Molecule.from_rdkit(mol_file_name)
    mol.bind_to_run(run, "rad", "summary")
    wandb.Molecule.seq_to_json([mol], run, "rad", "summary")

    assert os.path.exists(mol._path)


def test_molecule_from_rdkit_invalid_input():
    """Ensure that wandb.Molecule.from_rdkit errs on invalid input."""
    mol_file_name = "test"
    with pytest.raises(ValueError):
        wandb.Molecule.from_rdkit(mol_file_name)


################################################################################
# Test wandb.Html
################################################################################


def test_html_str(mock_run):
    run = mock_run()
    html_str = "<html><body><h1>Hello</h1></body></html>"
    html = wandb.Html(html_str)
    html.bind_to_run(run, "rad", "summary")
    wandb.Html.seq_to_json([html], run, "rad", "summary")
    assert os.path.exists(html._path)
    assert html == wandb.Html(html_str)


def test_html_styles():
    pre = (
        '<base target="_blank"><link rel="stylesheet" type="text/css" '
        'href="https://app.wandb.ai/normalize.css" />'
    )
    html = wandb.Html("<html><body><h1>Hello</h1></body></html>")
    assert (
        html.html == "<html><head>" + pre + "</head><body><h1>Hello</h1></body></html>"
    )
    html = wandb.Html("<html><head></head><body><h1>Hello</h1></body></html>")
    assert (
        html.html == "<html><head>" + pre + "</head><body><h1>Hello</h1></body></html>"
    )
    html = wandb.Html("<h1>Hello</h1>")
    assert html.html == pre + "<h1>Hello</h1>"
    html = wandb.Html("<h1>Hello</h1>", inject=False)
    assert html.html == "<h1>Hello</h1>"


def test_html_file(mock_run):
    run = mock_run()
    with open("test.html", "w") as f:
        f.write("<html><body><h1>Hello</h1></body></html>")
    html = wandb.Html(open("test.html"))
    html.bind_to_run(run, "rad", "summary")
    wandb.Html.seq_to_json([html, html], run, "rad", "summary")

    assert os.path.exists(html._path)


def test_html_file_path(mock_run):
    run = mock_run()
    with open("test.html", "w") as f:
        f.write("<html><body><h1>Hello</h1></body></html>")
    html = wandb.Html("test.html")
    html.bind_to_run(run, "rad", "summary")
    wandb.Html.seq_to_json([html, html], run, "rad", "summary")

    assert os.path.exists(html._path)


################################################################################
# Test wandb.Table
################################################################################


@pytest.fixture
def table_data():
    yield [
        ["a", 1, True],
        ["b", 2, False],
        ["c", 3, True],
    ]


def test_table_default():
    table = wandb.Table()
    table.add_data(
        "Some awesome text",
        "Positive",
        "Negative",
    )
    assert table._to_table_json() == {
        "data": [
            [
                "Some awesome text",
                "Positive",
                "Negative",
            ]
        ],
        "columns": [
            "Input",
            "Output",
            "Expected",
        ],
    }


@pytest.mark.parametrize(
    ["a", "b"],
    [
        (  # Invalid Type
            wandb.Table(
                data=[
                    [1, 2, 3],
                    [4, 5, 6],
                ]
            ),
            {},
        ),
        (  # Mismatch Rows
            wandb.Table(
                data=[
                    [1, 2, 3],
                    [4, 5, 6],
                ]
            ),
            wandb.Table(
                data=[
                    [1, 2, 3],
                ]
            ),
        ),
        (  # Mismatch Columns
            wandb.Table(
                data=[
                    [1, 2, 3],
                    [4, 5, 6],
                ]
            ),
            wandb.Table(
                data=[
                    [1, 2, 3],
                    [4, 5, 6],
                ],
                columns=["a", "b", "c"],
            ),
        ),
        (  # Mismatch Types
            wandb.Table(
                data=[
                    [1, 2, 3],
                ]
            ),
            wandb.Table(
                data=[
                    ["1", "2", "3"],
                ]
            ),
        ),
        (  # Mismatch Data
            wandb.Table(
                data=[
                    [1, 2, 3],
                    [4, 5, 6],
                ]
            ),
            wandb.Table(
                data=[
                    [1, 2, 3],
                    [4, 5, 100],
                ]
            ),
        ),
    ],
)
def test_table_eq_debug_mismatch(a, b):
    with pytest.raises(AssertionError):
        a._eq_debug(b, True)
    assert a != b


def test_table_eq_debug_match():
    a = wandb.Table(
        data=[
            [1, 2, 3],
            [4, 5, 6],
        ]
    )
    b = wandb.Table(
        data=[
            [1, 2, 3],
            [4, 5, 6],
        ]
    )
    a._eq_debug(b, True)
    assert a == b


def test_table_custom():
    table = wandb.Table(["Foo", "Bar"])
    table.add_data("So", "Cool")
    table.add_row("&", "Rad")
    assert table._to_table_json() == {
        "data": [["So", "Cool"], ["&", "Rad"]],
        "columns": ["Foo", "Bar"],
    }
    df = pd.DataFrame(columns=["Foo", "Bar"], data=[["So", "Cool"], ["&", "Rad"]])
    table_df = wandb.Table(dataframe=df)
    assert table._to_table_json() == table_df._to_table_json()


def test_table_init():
    table = wandb.Table(
        data=[
            ["Some awesome text", "Positive", "Negative"],
        ]
    )
    assert table._to_table_json() == {
        "data": [
            ["Some awesome text", "Positive", "Negative"],
        ],
        "columns": [
            "Input",
            "Output",
            "Expected",
        ],
    }


def test_table_from_list(table_data):
    table = wandb.Table(data=table_data)
    assert table.data == table_data

    with pytest.raises(AssertionError):
        # raises when user accidentally overrides columns
        table = wandb.Table(table_data)

    with pytest.raises(AssertionError):
        # raises when user uses list in "dataframe"
        table = wandb.Table(dataframe=table_data)

    # legacy
    table = wandb.Table(rows=table_data)
    assert table.data == table_data


def test_table_iterator(table_data):
    table = wandb.Table(data=table_data)
    for ndx, row in table.iterrows():
        assert row == table_data[ndx]

    table = wandb.Table(data=[])
    assert len([(ndx, row) for ndx, row in table.iterrows()]) == 0


def test_table_from_numpy(table_data):
    np_data = np.array(table_data)
    table = wandb.Table(data=np_data)
    assert table.data == np_data.tolist()

    with pytest.raises(AssertionError):
        # raises when user accidentally overrides columns
        table = wandb.Table(np_data)

    with pytest.raises(AssertionError):
        # raises when user uses list in "dataframe"
        table = wandb.Table(dataframe=np_data)


def test_table_from_pandas(table_data):
    pd_data = pd.DataFrame(table_data)
    table = wandb.Table(data=pd_data)
    assert table.data == table_data

    with pytest.raises(AssertionError):
        # raises when user accidentally overrides columns
        table = wandb.Table(pd_data)

    # legacy
    table = wandb.Table(dataframe=pd_data)
    assert table.data == table_data


def test_table_column_style():
    # Test Base Cases
    table1 = wandb.Table(columns=[], data=[])
    table1.add_column("number", [1, 2, 3])
    table1.add_data(4)
    with pytest.raises(AssertionError):
        table1.add_column("strings", ["a"])
    table1.add_column("strings", ["a", "b", "c", "d"])
    table1.set_pk("strings")
    table1.add_data(5, "e")
    table1.add_column("np_numbers", np.array([101, 102, 103, 104, 105]))

    assert table1.data == [
        [1, "a", 101],
        [2, "b", 102],
        [3, "c", 103],
        [4, "d", 104],
        [5, "e", 105],
    ]

    assert table1.get_column("number") == [1, 2, 3, 4, 5]
    assert table1.get_column("strings") == ["a", "b", "c", "d", "e"]
    assert table1.get_column("np_numbers") == [101, 102, 103, 104, 105]

    assert np.all(
        table1.get_column("number", convert_to="numpy") == np.array([1, 2, 3, 4, 5])
    )
    assert np.all(
        table1.get_column("strings", convert_to="numpy")
        == np.array(["a", "b", "c", "d", "e"])
    )
    assert np.all(
        table1.get_column("np_numbers", convert_to="numpy")
        == np.array([101, 102, 103, 104, 105])
    )

    ndxs = table1.get_index()
    assert ndxs == [0, 1, 2, 3, 4]
    assert [ndx._table == table1 for ndx in ndxs]

    # Test More Images and ndarrays
    rand_1 = np.random.randint(256, size=(2, 2, 3))
    rand_2 = np.random.randint(256, size=(2, 2, 3))
    rand_3 = np.random.randint(256, size=(2, 2, 3))
    img_1 = wandb.Image(rand_1)
    img_2 = wandb.Image(rand_2)
    img_3 = wandb.Image(rand_3)

    table2 = wandb.Table(columns=[], data=[])
    table2.add_column("np_data", [rand_1, rand_2])
    table2.add_column("image", [img_1, img_2])
    table2.add_data(rand_3, img_3)

    assert table2.data == [[rand_1, img_1], [rand_2, img_2], [rand_3, img_3]]
    assert np.all(
        table2.get_column("np_data", convert_to="numpy")
        == np.array([rand_1, rand_2, rand_3])
    )
    assert table2.get_column("image") == [img_1, img_2, img_3]
    _ = table2.get_column("image", convert_to="numpy")
    _ = np.array([rand_1, rand_2, rand_3])
    assert np.all(
        table2.get_column("image", convert_to="numpy")
        == np.array([rand_1, rand_2, rand_3])
    )

    table3 = wandb.Table(columns=[], data=[])
    table3.add_column("table1_fk", table1.get_column("strings"))
    assert table3.get_column("table1_fk")[0]._table == table1


def test_ndarrays_in_tables():
    rows = 10
    d = 128
    c = 3
    nda_table = wandb.Table(
        columns=["ndarray"], data=np.random.randint(255, size=(rows, 1, d, d, c))
    )
    nda_table.add_data(np.random.randint(255, size=(d, d, c)))
    nda_table.add_data(np.random.randint(255, size=(d, d, c)).tolist())
    with pytest.raises(TypeError):
        nda_table.add_data(np.random.randint(255, size=(d + 1, d, c)))
    with pytest.raises(TypeError):
        nda_table.add_data(np.random.randint(255, size=(d + 1, d, c)).tolist())

    assert any(
        [
            isinstance(t, _dtypes.NDArrayType)
            for t in nda_table._column_types.params["type_map"]["ndarray"].params[
                "allowed_types"
            ]
        ]
    )

    nda_table = wandb.Table(columns=[], data=[])
    nda_table.add_column(
        "odd_col",
        [[[i], [i]] for i in range(rows)] + [np.random.randint(255, size=(2, 1))],
    )

    assert isinstance(
        nda_table._column_types.params["type_map"]["odd_col"],
        _dtypes.ListType,
    )

    nda_table.cast("odd_col", _dtypes.NDArrayType(shape=(2, 1)))
    nda_table.add_data(np.random.randint(255, size=(2, 1)))
    nda_table.add_data(np.random.randint(255, size=(2, 1)).tolist())
    with pytest.raises(TypeError):
        nda_table.add_data(np.random.randint(255, size=(2, 2)))
    with pytest.raises(TypeError):
        nda_table.add_data(np.random.randint(255, size=(2, 2)).tolist())

    assert isinstance(
        nda_table._column_types.params["type_map"]["odd_col"],
        _dtypes.NDArrayType,
    )


################################################################################
# Test wandb.Object3D
################################################################################


@pytest.fixture
def point_cloud_1():
    yield np.array(
        [
            [0, 0, 0, 1],
            [0, 0, 1, 13],
            [0, 1, 0, 2],
            [0, 1, 0, 4],
        ]
    )


@pytest.fixture
def point_cloud_2():
    yield np.array(
        [
            [0, 0, 0],
            [0, 0, 1],
            [0, 1, 0],
            [0, 1, 0],
        ]
    )


@pytest.fixture
def point_cloud_3():
    yield np.array(
        [
            [0, 0, 0, 100, 100, 100],
            [0, 0, 1, 100, 100, 100],
            [0, 1, 0, 100, 100, 100],
            [0, 1, 0, 100, 100, 100],
        ]
    )


def test_object3d_numpy(
    mock_run,
    point_cloud_1,
    point_cloud_2,
    point_cloud_3,
):
    run = mock_run()
    obj1 = wandb.Object3D(point_cloud_1)
    obj2 = wandb.Object3D(point_cloud_2)
    obj3 = wandb.Object3D(point_cloud_3)
    obj1.bind_to_run(run, "object3d", 0)
    obj2.bind_to_run(run, "object3d", 1)
    obj3.bind_to_run(run, "object3d", 2)
    assert obj1.to_json(run)["_type"] == "object3D-file"
    assert obj1.to_json(run)["path"].endswith(".pts.json")
    assert obj2.to_json(run)["_type"] == "object3D-file"
    assert obj2.to_json(run)["path"].endswith(".pts.json")
    assert obj3.to_json(run)["_type"] == "object3D-file"
    assert obj3.to_json(run)["path"].endswith(".pts.json")


def test_object3d_from_numpy(
    mock_run,
    point_cloud_1,
    point_cloud_2,
    point_cloud_3,
):
    run = mock_run()
    obj1 = wandb.Object3D.from_numpy(point_cloud_1)
    obj2 = wandb.Object3D.from_numpy(point_cloud_2)
    obj3 = wandb.Object3D.from_numpy(point_cloud_3)
    obj1.bind_to_run(run, "object3d", 0)
    obj2.bind_to_run(run, "object3d", 1)
    obj3.bind_to_run(run, "object3d", 2)
    assert obj1.to_json(run)["_type"] == "object3D-file"
    assert obj1.to_json(run)["path"].endswith(".pts.json")
    assert obj2.to_json(run)["_type"] == "object3D-file"
    assert obj2.to_json(run)["path"].endswith(".pts.json")
    assert obj3.to_json(run)["_type"] == "object3D-file"
    assert obj3.to_json(run)["path"].endswith(".pts.json")


def test_object3d_dict(mock_run):
    run = mock_run()
    obj = wandb.Object3D(
        {
            "type": "lidar/beta",
        }
    )
    obj.bind_to_run(run, "object3D", 0)
    assert obj.to_json(run)["_type"] == "object3D-file"
    assert obj.to_json(run)["path"].endswith(".pts.json")


def test_object3d_from_point_cloud(mock_run):
    run = mock_run()
    obj = wandb.Object3D.from_point_cloud([], [], [], "lidar/beta")
    obj.bind_to_run(run, "object3D", 0)
    assert obj.to_json(run)["_type"] == "object3D-file"
    assert obj.to_json(run)["path"].endswith(".pts.json")


def test_object3d_from_point_cloud_default_type(mock_run):
    run = mock_run()
    obj = wandb.Object3D.from_point_cloud([], [], [])
    obj.bind_to_run(run, "object3D", 0)
    assert obj.to_json(run)["_type"] == "object3D-file"
    assert obj.to_json(run)["path"].endswith(".pts.json")


def test_object3d_from_point_cloud_invalid():
    with pytest.raises(ValueError):
        wandb.Object3D.from_point_cloud([], [], [], "invalid point cloud type!")


def test_object3d_dict_invalid():
    with pytest.raises(ValueError):
        _ = wandb.Object3D(
            {
                "type": "INVALID",
            }
        )
    wandb.finish()


def test_object3d_dict_invalid_string():
    with pytest.raises(ValueError):
        _ = wandb.Object3D("INVALID")
    wandb.finish()


@pytest.mark.parametrize(
    "file_info",
    [
        {"name": "cube.obj", "path_endswith": ".obj"},
        {"name": "Box.gltf", "path_endswith": ".gltf"},
        {"name": "point_cloud.pts.json", "path_endswith": ".pts.json"},
    ],
)
def test_object3d_obj_open_file(mock_run, assets_path, file_info):
    run = mock_run()
    with open(assets_path(file_info["name"])) as open_file:
        obj = wandb.Object3D(open_file)
    obj.bind_to_run(run, "object3D", 0)
    assert obj.to_json(run)["_type"] == "object3D-file"
    assert obj.to_json(run)["path"].endswith(file_info["path_endswith"])


@pytest.mark.parametrize(
    "file_info",
    [
        {"name": "cube.obj", "path_endswith": ".obj"},
        {"name": "Box.gltf", "path_endswith": ".gltf"},
        {"name": "point_cloud.pts.json", "path_endswith": ".pts.json"},
    ],
)
def test_object3d_from_file_with_path(mock_run, assets_path, file_info):
    run = mock_run()
    full_path = str(assets_path(file_info["name"]))
    # precondition since this is how object_3d detects file path case
    assert isinstance(full_path, str)
    obj = wandb.Object3D.from_file(full_path)
    obj.bind_to_run(run, "object3D", 0)
    assert obj.to_json(run)["_type"] == "object3D-file"
    assert obj.to_json(run)["path"].endswith(file_info["path_endswith"])


@pytest.mark.parametrize(
    "file_info",
    [
        {"name": "cube.obj", "type": "obj", "path_endswith": ".obj"},
        {"name": "Box.gltf", "type": "gltf", "path_endswith": ".gltf"},
        {
            "name": "point_cloud.pts.json",
            "type": "pts.json",
            "path_endswith": ".pts.json",
        },
    ],
)
def test_object3d_from_file_with_textio(mock_run, assets_path, file_info):
    run = mock_run()
    with open(assets_path(file_info["name"])) as textio:
        # precondition, since read prop is how object_3d detects textio case
        assert hasattr(textio, "read")
        obj = wandb.Object3D(textio, file_type=file_info["type"])
        obj.bind_to_run(run, "object3D", 0)
        assert obj.to_json(run)["_type"] == "object3D-file"
        assert obj.to_json(run)["path"].endswith(file_info["path_endswith"])


def test_object3d_from_file_with_textio_invalid_file_type(assets_path):
    textio = io.StringIO("some text")
    with pytest.raises(ValueError):
        _ = wandb.Object3D.from_file(textio)


def test_object3d_from_file_with_textio_missing_file_type(mock_run, assets_path):
    run = mock_run()
    with open(assets_path("point_cloud.pts.json")) as textio:
        assert hasattr(textio, "read")
        obj = wandb.Object3D.from_file(textio)
        obj.bind_to_run(run, "object3D", 0)
        assert obj.to_json(run)["_type"] == "object3D-file"
        assert obj.to_json(run)["path"].endswith(".pts.json")


@pytest.mark.parametrize(
    "file_info",
    [
        {"name": "cube.obj", "path_endswith": "obj"},
        {"name": "Box.gltf", "path_endswith": "gltf"},
        {"name": "point_cloud.pts.json", "path_endswith": ".pts.json"},
    ],
)
def test_object3d_from_file_with_open_file(mock_run, assets_path, file_info):
    run = mock_run()
    with open(assets_path(file_info["name"])) as open_file:
        # precondition, since this is how object_3d detects open file case
        assert hasattr(open_file, "name")
        obj = wandb.Object3D(open_file)
        obj.bind_to_run(run, "object3D", 0)
        assert obj.to_json(run)["_type"] == "object3D-file"
        assert obj.to_json(run)["path"].endswith(file_info["path_endswith"])


def test_object3d_textio(mock_run, assets_path):
    run = mock_run()
    with open(assets_path("Box.gltf")) as f:
        io_obj = io.StringIO(f.read())

    obj = wandb.Object3D(io_obj, file_type="obj")
    obj.bind_to_run(run, "object3D", 0)
    assert obj.to_json(run)["_type"] == "object3D-file"
    assert obj.to_json(run)["path"].endswith(".obj")


@pytest.mark.parametrize(
    "object3d",
    [
        [[1, 2, 3]],  # looks valid, but is sequence
        np.array([1]),
        np.array(
            [
                [1, 2],
                [3, 4],
                [1, 2],
            ]
        ),
        np.array([1, 3, 4, 5, 6, 7, 8, 8, 3]),
    ],
)
def test_object3d_unsupported_numpy(object3d):
    with pytest.raises(ValueError):
        wandb.Object3D(object3d)
    with pytest.raises(ValueError):
        wandb.Object3D.from_numpy(object3d)


def test_object3d_unsupported_io(assets_path):
    with open(assets_path("Box.gltf")) as f:
        io_obj = io.StringIO(f.read())
    with pytest.raises(ValueError):
        wandb.Object3D(io_obj)


def test_object3d_seq_to_json(mock_run, point_cloud_1, assets_path):
    run = mock_run()

    objects = [wandb.Object3D(point_cloud_1)]
    with open(assets_path("Box.gltf")) as f:
        objects.append(wandb.Object3D(f))
    with open(assets_path("cube.obj")) as f:
        objects.append(wandb.Object3D(f))

    for o in objects:
        o.bind_to_run(run, "pc", 1)

    obj = wandb.Object3D.seq_to_json(objects, run, "pc", 1)

    for i in range(3):
        assert os.path.exists(
            os.path.join(run.dir, "media", "object3D", obj["filenames"][i])
        )
    assert obj["_type"] == "object3D"
    assert obj["count"] == 3


def test_object3d_label_is_optional(mock_run):
    box_with_label = {
        "corners": [],
        "label": "i am a label",
        "color": [0, 0, 0],
    }
    box_no_label = {"corners": [], "color": [0, 0, 0]}
    wandb.Object3D.from_point_cloud(points=[], boxes=[box_no_label, box_with_label])


def test_object3d_score_is_optional(mock_run):
    box_with_score = {"corners": [], "score": 95, "color": [0, 0, 0]}
    box_no_score = {"corners": [], "color": [0, 0, 0]}
    wandb.Object3D.from_point_cloud(points=[], boxes=[box_no_score, box_with_score])


################################################################################
# Test wandb.Graph
################################################################################


def test_graph():
    graph = wandb.Graph()
    node_a = data_types.Node("a", "Node A", size=(4,))
    node_b = data_types.Node("b", "Node B", size=(16,))
    graph.add_node(node_a)
    graph.add_node(node_b)
    graph.add_edge(node_a, node_b)
    assert graph._to_graph_json() == {
        "edges": [["a", "b"]],
        "format": "keras",
        "nodes": [
            {
                "id": "a",
                "name": "Node A",
                "size": (4,),
            },
            {
                "id": "b",
                "name": "Node B",
                "size": (16,),
            },
        ],
    }


################################################################################
# Test wandb.PartitionedTable
################################################################################


def test_partitioned_table():
    partition_table = wandb.data_types.PartitionedTable(parts_path="parts")
    assert len([(ndx, row) for ndx, row in partition_table.iterrows()]) == 0
    assert partition_table == wandb.data_types.PartitionedTable(parts_path="parts")
    assert partition_table != wandb.data_types.PartitionedTable(parts_path="parts2")


################################################################################
# Test wandb.Html
################################################################################


def test_wandb_html_with_directory(tmp_path):
    html = wandb.Html(str(tmp_path), inject=False)

    assert html._is_tmp is True
    assert html._path is not None
    assert os.path.exists(html._path)
    with open(html._path) as f:
        assert f.read() == str(tmp_path)


def test_wandb_html_with_html_file(tmp_path):
    html_file = tmp_path / "index.html"
    html_file.write_text("Hello, world!")

    html = wandb.Html(str(html_file), inject=False)

    assert html._is_tmp is False
    assert html._path is not None
    assert html._path == str(html_file)
    assert os.path.exists(html._path)
    with open(html._path) as f:
        assert f.read() == "Hello, world!"


def test_wandb_html_with_html_file_skip_file_check(tmp_path):
    html_file = tmp_path / "index.html"
    html_file.write_text("Hello, world!")

    html = wandb.Html(str(html_file), inject=False, data_is_not_path=True)

    assert html._is_tmp is True
    assert html._path is not None
    with open(html._path) as f:
        assert f.read() == str(html_file)


def test_wandb_html_with_non_html_file(tmp_path):
    file = tmp_path / "index.txt"
    file.write_text("Hello, world!")

    html = wandb.Html(str(file), inject=False)

    assert html._is_tmp is True
    with open(html._path) as f:
        assert f.read() == str(file)


################################################################################
# Test various data types
################################################################################


def test_numpy_arrays_to_list():
    conv = _numpy_arrays_to_lists
    assert conv(np.array(1)) == [1]
    assert conv(np.array((1, 2))) == [1, 2]
    assert conv([np.array((1, 2))]) == [[1, 2]]
    assert conv(np.array(({"a": [np.array((1, 2))]}, 3))) == [{"a": [[1, 2]]}, 3]


def test_log_uint8_image():
    pytest.importorskip("torchvision")
    from torchvision.io import decode_image

    with open("temp.png", "wb") as temp:
        # Create and save image
        imarray = np.random.rand(100, 100, 3) * 255
        im = Image.fromarray(imarray.astype("uint8")).convert("RGBA")
        im.save(temp.name)

        # Reading with torch vision
        image = decode_image(temp.name)

        torch_vision = wandb.Image(image)
        path_im = wandb.Image(temp.name)

        path_im, torch_vision = np.array(path_im.image), np.array(torch_vision.image)
        assert np.array_equal(path_im, torch_vision)


@pytest.mark.parametrize("file_type", ["jpeg", "jpg"])
@pytest.mark.parametrize(
    "data",
    [
        pytest.param(
            np.random.rand(2, 2, 4) * 255,
            id="numpy_array",
        ),
        pytest.param(
            torch.rand(4, 3, 3) * 255,
            id="pytorch_tensor",
        ),
    ],
)
def test_init_image_jpeg_removes_transparency(data, file_type, mock_wandb_log):
    wandb_img = wandb.Image(data, file_type=file_type)

    mock_wandb_log.assert_warned(
        "JPEG format does not support transparency. Ignoring alpha channel.",
    )
    assert wandb_img.format == file_type


@pytest.mark.parametrize("file_type", ["jpeg", "jpg", "png"])
def test_wandb_image_with_matplotlib_figure(file_type):
    fig = plt.figure()
    wandb_img = wandb.Image(fig, file_type=file_type)
    assert wandb_img.format == file_type
