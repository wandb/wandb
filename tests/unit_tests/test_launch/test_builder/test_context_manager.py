"""Tests for the BuildContextManager class in the builder module."""

import pathlib
import shutil
from unittest.mock import MagicMock

import pytest
from wandb.sdk.launch._project_spec import EntryPoint
from wandb.sdk.launch.builder.build import image_tag_from_dockerfile_and_source
from wandb.sdk.launch.builder.context_manager import BuildContextManager
from wandb.sdk.launch.errors import LaunchError
from wandb.sdk.launch.utils import get_current_python_version


@pytest.fixture
def mock_git_project(mocker, tmp_path):
    mock_project = MagicMock()
    mock_project.project_dir = tmp_path
    mock_project.python_version = "3.8"
    mock_project.job_dockerfile = None
    mock_project.job_build_context = None
    mock_project.override_dockerfile = None
    mock_project.override_entrypoint.command = ["python", "entrypoint.py"]
    mock_project.override_entrypoint.name = "entrypoint.py"
    mock_project.get_image_source_string.return_value = "image_source"
    mock_project.accelerator_base_image = None
    mock_project.get_job_entry_point.return_value = mock_project.override_entrypoint
    mocker.patch(
        "wandb.sdk.launch.builder.context_manager.get_docker_user",
        return_value=("docker_user", 1000),
    )
    mocker.patch(
        "wandb.sdk.launch.builder.build.docker.is_buildx_installed",
        return_value=False,
    )
    return mock_project


def test_create_build_context_wandb_dockerfile(mock_git_project):
    """Test that a Dockerfile is generated when no Dockerfile is specified.

    The generated Dockerfile should include the Python version, the job's
    requirements, and the entrypoint.
    """
    (mock_git_project.project_dir / "requirements.txt").write_text("wandb")
    (mock_git_project.project_dir / "entrypoint.py").write_text("import wandb")

    build_context_manager = BuildContextManager(mock_git_project)
    path, image_tag = build_context_manager.create_build_context("docker")

    path = pathlib.Path(path)
    dockerfile = (path / "Dockerfile.wandb").read_text()
    assert "FROM python:3.8" in dockerfile
    assert "uv pip install -r requirements.txt" in dockerfile
    assert (path / "src" / "entrypoint.py").exists()
    assert (path / "src" / "requirements.txt").exists()
    assert (
        image_tag == "62143254"
    )  # This is the hash of the Dockerfile + image_source_string.


def test_create_build_context_override_dockerfile(mock_git_project):
    """Test that a custom Dockerfile is used when specified."""
    (mock_git_project.project_dir / "Dockerfile").write_text("FROM custom:3.8")
    mock_git_project.override_dockerfile = "Dockerfile"

    build_context_manager = BuildContextManager(mock_git_project)
    path, image_tag = build_context_manager.create_build_context("docker")

    path = pathlib.Path(path)
    dockerfile = (path / "Dockerfile.wandb").read_text()
    assert dockerfile.strip() == "FROM custom:3.8"
    assert (
        image_tag == "6390dc92"
    )  # This is the hash of the Dockerfile + image_source_string.


def test_create_build_context_dockerfile_dot_wandb(mock_git_project):
    """Tests that a Dockerfile.wandb is used when found adjacent to the entrypoint."""
    mock_git_project.override_entrypoint.name = "subdir/entrypoint.py"
    mock_git_project.override_entrypoint.command = ["python", "subdir/entrypoint.py"]
    subdir = mock_git_project.project_dir / "subdir"
    subdir.mkdir()
    (subdir / "Dockerfile.wandb").write_text("FROM custom:3.8 # dockerfile.wandb")
    (subdir / "entrypoint.py").write_text("import wandb")

    build_context_manager = BuildContextManager(mock_git_project)
    path, image_tag = build_context_manager.create_build_context("docker")

    path = pathlib.Path(path)
    dockerfile = (path / "Dockerfile.wandb").read_text()
    assert dockerfile.strip() == "FROM custom:3.8 # dockerfile.wandb"
    assert (
        image_tag == "74fc4318"
    )  # This is the hash of the Dockerfile + image_source_string.


def test_create_build_context_dockerfile_dot_wandb_rebases_override_entrypoint(
    mock_git_project,
):
    """An override that runs the job's script gets the in-image script path.

    The override's arguments are kept.
    """
    job_entrypoint = EntryPoint(
        "subdir/entrypoint.py", ["python", "subdir/entrypoint.py"]
    )
    override_entrypoint = EntryPoint(
        "subdir/entrypoint.py", ["python", "subdir/entrypoint.py", "--epochs", "3"]
    )
    mock_git_project.get_job_entry_point.return_value = job_entrypoint
    mock_git_project.override_entrypoint = override_entrypoint
    subdir = mock_git_project.project_dir / "subdir"
    subdir.mkdir()
    (subdir / "Dockerfile.wandb").write_text("FROM custom:3.8 # dockerfile.wandb")
    (subdir / "entrypoint.py").write_text("import wandb")

    BuildContextManager(mock_git_project).create_build_context("docker")

    assert job_entrypoint.command == ["python", "entrypoint.py"]
    assert override_entrypoint.command == ["python", "entrypoint.py", "--epochs", "3"]
    assert override_entrypoint.name == "entrypoint.py"


def test_create_build_context_dockerfile_dot_wandb_keeps_other_override_script(
    mock_git_project,
):
    """An override that runs a different script is left unchanged."""
    job_entrypoint = EntryPoint(
        "subdir/entrypoint.py", ["python", "subdir/entrypoint.py"]
    )
    override_entrypoint = EntryPoint(
        "eval.py", ["python", "eval.py", "--split", "test"]
    )
    mock_git_project.get_job_entry_point.return_value = job_entrypoint
    mock_git_project.override_entrypoint = override_entrypoint
    subdir = mock_git_project.project_dir / "subdir"
    subdir.mkdir()
    (subdir / "Dockerfile.wandb").write_text("FROM custom:3.8 # dockerfile.wandb")
    (subdir / "entrypoint.py").write_text("import wandb")

    BuildContextManager(mock_git_project).create_build_context("docker")

    assert override_entrypoint.command == ["python", "eval.py", "--split", "test"]


def test_create_build_context_job_dockerfile(mock_git_project):
    """Test that a custom Dockerfile is used when specified in the job config."""
    (mock_git_project.project_dir / "Dockerfile").write_text("FROM custom:3.8")
    mock_git_project.job_dockerfile = "Dockerfile"

    build_context_manager = BuildContextManager(mock_git_project)
    path, image_tag = build_context_manager.create_build_context("docker")

    path = pathlib.Path(path)
    dockerfile = (path / "Dockerfile.wandb").read_text()
    assert dockerfile.strip() == "FROM custom:3.8"
    assert (
        image_tag == "6390dc92"
    )  # This is the hash of the Dockerfile + image_source_string.


def test_create_build_context_job_build_context(mock_git_project):
    """Test that a custom build context is used when specified in the job config."""
    subdir = mock_git_project.project_dir / "subdir"
    subdir.mkdir()
    (subdir / "Dockerfile").write_text("FROM custom:3.8")
    mock_git_project.job_build_context = "subdir"
    mock_git_project.job_dockerfile = "Dockerfile"

    build_context_manager = BuildContextManager(mock_git_project)
    path, image_tag = build_context_manager.create_build_context("docker")

    path = pathlib.Path(path)
    dockerfile = (path / "Dockerfile.wandb").read_text()
    assert dockerfile.strip() == "FROM custom:3.8"
    assert (
        image_tag == "6390dc92"
    )  # This is the hash of the Dockerfile + image_source_string.


def test_create_build_context_buildx_enabled(mocker, mock_git_project):
    """Test that a Dockerfile is generated when buildx is enabled."""
    (mock_git_project.project_dir / "requirements.txt").write_text("wandb")
    (mock_git_project.project_dir / "entrypoint.py").write_text("import wandb")
    mocker.patch(
        "wandb.sdk.launch.builder.build.docker.is_buildx_installed",
        return_value=True,
    )

    build_context_manager = BuildContextManager(mock_git_project)
    path, image_tag = build_context_manager.create_build_context("docker")

    path = pathlib.Path(path)
    dockerfile = (path / "Dockerfile.wandb").read_text()
    assert "FROM python:3.8" in dockerfile
    assert "uv pip install -r requirements.txt" in dockerfile
    assert "RUN WANDB_DISABLE_CACHE=true" not in dockerfile
    assert (path / "src" / "entrypoint.py").exists()
    assert (path / "src" / "requirements.txt").exists()
    assert (
        image_tag == "f17a9120"
    )  # This is the hash of the Dockerfile + image_source_string.


@pytest.mark.parametrize(
    "python_version",
    [
        "3.10\nRUN touch /tmp/runtime_injected\n#",
        "3\nRUN touch /tmp/runtime_injected\n#.12",
        # Truncates to a clean 3.10 but would put a newline in runtime.txt.
        "3.10.1\nRUN touch /tmp/runtime_injected",
        "CPython 3.11.11",
        "python-3.10",
        3.1,
    ],
)
def test_create_build_context_rejects_invalid_python_version(
    mock_git_project, python_version
):
    (mock_git_project.project_dir / "entrypoint.py").write_text("import wandb")
    mock_git_project.python_version = python_version

    build_context_manager = BuildContextManager(mock_git_project)
    with pytest.raises(LaunchError, match="Invalid Python version"):
        build_context_manager.create_build_context("docker")

    # Nothing is written to the build context before the version is checked.
    assert not any(pathlib.Path(build_context_manager._directory).iterdir())


@pytest.mark.parametrize(
    "python_version, expected",
    [("3.12.4", "3.12"), ("3.13.0rc2", "3.13"), ("3.12.0+", "3.12")],
)
def test_create_build_context_truncates_python_version(
    mock_git_project, python_version, expected
):
    (mock_git_project.project_dir / "entrypoint.py").write_text("import wandb")
    mock_git_project.python_version = python_version

    build_context_manager = BuildContextManager(mock_git_project)
    path, _ = build_context_manager.create_build_context("docker")

    path = pathlib.Path(path)
    dockerfile = (path / "Dockerfile.wandb").read_text()
    assert f"FROM python:{expected} as build" in dockerfile
    assert f"FROM python:{expected}-bookworm as base" in dockerfile
    assert (path / "src" / "runtime.txt").read_text() == f"python-{python_version}"


def test_create_build_context_job_dockerfile_ignores_python_version(
    mock_git_project,
):
    """A job that brings its own Dockerfile never uses the Python version."""
    (mock_git_project.project_dir / "Dockerfile").write_text("FROM custom:3.8")
    mock_git_project.job_dockerfile = "Dockerfile"
    mock_git_project.python_version = "CPython 3.11.11"

    build_context_manager = BuildContextManager(mock_git_project)
    path, _ = build_context_manager.create_build_context("docker")

    dockerfile = (pathlib.Path(path) / "Dockerfile.wandb").read_text()
    assert dockerfile.strip() == "FROM custom:3.8"


@pytest.mark.parametrize("python_version", [None, ""])
def test_create_build_context_empty_python_version_uses_current(
    mock_git_project, python_version
):
    (mock_git_project.project_dir / "entrypoint.py").write_text("import wandb")
    mock_git_project.python_version = python_version

    build_context_manager = BuildContextManager(mock_git_project)
    path, _ = build_context_manager.create_build_context("docker")

    path = pathlib.Path(path)
    py_version, _ = get_current_python_version()
    dockerfile = (path / "Dockerfile.wandb").read_text()
    assert f"FROM python:{py_version} as build" in dockerfile
    assert not (path / "src" / "runtime.txt").exists()


@pytest.mark.parametrize(
    "field", ["job_build_context", "job_dockerfile", "override_dockerfile"]
)
def test_create_build_context_rejects_paths_outside_project(
    mocker, mock_git_project, tmp_path_factory, field
):
    elsewhere = tmp_path_factory.mktemp("elsewhere")
    (elsewhere / "Dockerfile").write_text("FROM elsewhere")
    path = elsewhere if field == "job_build_context" else elsewhere / "Dockerfile"
    setattr(mock_git_project, field, str(path))
    copytree = mocker.spy(shutil, "copytree")

    with pytest.raises(LaunchError, match="resolves outside of"):
        BuildContextManager(mock_git_project).create_build_context("docker")
    copytree.assert_not_called()


@pytest.mark.parametrize(
    "link_name, job_dockerfile",
    [("runtime.txt", None), ("Dockerfile.wandb", "Dockerfile")],
)
def test_create_build_context_does_not_write_through_symlinks(
    mock_git_project, tmp_path_factory, link_name, job_dockerfile
):
    outside = tmp_path_factory.mktemp("elsewhere") / "target"
    outside.write_text("original")
    (mock_git_project.project_dir / "entrypoint.py").write_text("import wandb")
    (mock_git_project.project_dir / "requirements.txt").write_text("wandb")
    (mock_git_project.project_dir / "Dockerfile").write_text("FROM custom:3.8")
    (mock_git_project.project_dir / link_name).symlink_to(outside)
    mock_git_project.job_dockerfile = job_dockerfile

    path, _ = BuildContextManager(mock_git_project).create_build_context("docker")

    assert outside.read_text() == "original"
    staged = pathlib.Path(path) / ("src" if job_dockerfile is None else "") / link_name
    assert staged.is_file() and not staged.is_symlink()


def test_create_build_context_stages_adjacent_dockerfile(mock_git_project):
    """A Dockerfile.wandb that links to a shared in-repo Dockerfile still builds."""
    mock_git_project.override_entrypoint.name = "app/entrypoint.py"
    app = mock_git_project.project_dir / "app"
    app.mkdir()
    (app / "entrypoint.py").write_text("import wandb")
    (mock_git_project.project_dir / "Dockerfile").write_text("FROM shared")
    (app / "Dockerfile.wandb").symlink_to(pathlib.Path("..", "Dockerfile"))

    path, image_tag = BuildContextManager(mock_git_project).create_build_context(
        "docker"
    )

    staged = pathlib.Path(path) / "Dockerfile.wandb"
    assert not staged.is_symlink() and staged.read_text() == "FROM shared"
    assert image_tag == image_tag_from_dockerfile_and_source(
        mock_git_project, "FROM shared"
    )


def test_create_build_context_rejects_builder_input_outside_context(
    mock_git_project, tmp_path_factory
):
    outside = tmp_path_factory.mktemp("elsewhere") / "ignore"
    outside.write_text("*")
    (mock_git_project.project_dir / "Dockerfile").write_text("FROM custom:3.8")
    (mock_git_project.project_dir / ".dockerignore").symlink_to(outside)
    mock_git_project.job_dockerfile = "Dockerfile"

    with pytest.raises(LaunchError, match="resolves outside of"):
        BuildContextManager(mock_git_project).create_build_context("docker")
