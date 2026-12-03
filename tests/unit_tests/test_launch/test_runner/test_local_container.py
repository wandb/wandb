import os
import platform
import shlex
from unittest.mock import MagicMock

import pytest
from wandb.sdk.launch.errors import LaunchError
from wandb.sdk.launch.runner import local_container
from wandb.sdk.launch.runner.local_container import LocalContainerRunner


@pytest.fixture
def mock_launch_project(tmpdir):
    """Returns a mock LaunchProject object."""
    mock_project = MagicMock()
    mock_project.fill_macros.return_value = {
        "local-container": {"command": "echo hello world"}
    }
    mock_project.get_job_entry_point.return_value = MagicMock(command=["echo", "hello"])
    mock_project.project_dir = tmpdir
    mock_project.override_args = None
    mock_project.override_entrypoint = None
    yield mock_project


@pytest.fixture
def mock_pull_docker_image(mocker):
    """Patches the docker image pull method with a dummy."""
    mocker.patch(
        "wandb.sdk.launch.runner.local_container.pull_docker_image", return_value=None
    )


@pytest.fixture
def mock_popen(mocker):
    """Patches the subprocess.Popen method with a dummy."""
    _mock_popen = MagicMock()
    mocker.patch("subprocess.Popen", _mock_popen)
    return _mock_popen


@pytest.mark.asyncio
async def test_local_container_runner(
    mock_launch_project, test_settings, mock_pull_docker_image, test_api, mock_popen
):
    runner = LocalContainerRunner(
        test_api, {"SYNCHRONOUS": True}, MagicMock(), MagicMock()
    )
    image_uri = "test-image-uri"
    mock_launch_project.docker_image = image_uri
    await runner.run(mock_launch_project, image_uri)


@pytest.mark.asyncio
async def test_local_container_base_image_job(
    mock_launch_project, test_settings, mock_pull_docker_image, test_api, mock_popen
):
    """Test that we modify the docker run command to mount source code into base image.

    This should happen when the launch project has the job_base_image attribute set.
    """
    runner = LocalContainerRunner(
        test_api, {"SYNCHRONOUS": True}, MagicMock(), MagicMock()
    )
    image_uri = "test-image-uri"
    mock_launch_project.job_base_image = image_uri
    mock_launch_project.resolved_working_dir = "/mnt/wandb"

    await runner.run(mock_launch_project, image_uri)
    command = mock_popen.call_args[0][0]
    if os.name == "nt":
        assert command[:2] == ["cmd", "/C"]
    else:
        assert command[1] == "-c"
        assert os.path.basename(command[0]) in ("bash", "sh")
    docker_command = command[2].split(" ")
    assert docker_command[:7] == [
        "docker",
        "run",
        "--rm",
        "--command",
        "'echo",
        "hello",
        "world'",
    ]
    mount_string = f"{mock_launch_project.project_dir}:/mnt/wandb"
    if platform.system() == "Windows":
        mount_string = f"'{mount_string}'"
    assert docker_command[7:9] == ["--volume", mount_string]
    assert docker_command[9:11] == ["--workdir", "/mnt/wandb"]


def _docker_command_tokens(mock_popen) -> list[str]:
    command = mock_popen.call_args[0][0]
    return shlex.split(command[2], posix=os.name != "nt")


@pytest.mark.asyncio
async def test_local_container_uses_override_entrypoint(
    mock_launch_project, test_settings, mock_pull_docker_image, test_api, mock_popen
):
    runner = LocalContainerRunner(
        test_api, {"SYNCHRONOUS": True}, MagicMock(), MagicMock()
    )
    image_uri = "test-image-uri"
    mock_launch_project.docker_image = image_uri
    mock_launch_project.override_entrypoint = MagicMock(
        command=["python", "train.py", "--data-artifact", "data:v1"]
    )
    mock_launch_project.override_args = ["--epochs", "3"]

    await runner.run(mock_launch_project, image_uri)

    tokens = _docker_command_tokens(mock_popen)
    assert tokens[tokens.index("--entrypoint") + 1] == "python"
    image_index = tokens.index(image_uri)
    assert tokens[image_index + 1 :] == [
        "train.py",
        "--data-artifact",
        "data:v1",
        "--epochs",
        "3",
    ]


@pytest.mark.asyncio
async def test_local_container_falls_back_to_job_entrypoint(
    mock_launch_project, test_settings, mock_pull_docker_image, test_api, mock_popen
):
    runner = LocalContainerRunner(
        test_api, {"SYNCHRONOUS": True}, MagicMock(), MagicMock()
    )
    image_uri = "test-image-uri"
    mock_launch_project.docker_image = image_uri

    await runner.run(mock_launch_project, image_uri)

    tokens = _docker_command_tokens(mock_popen)
    assert tokens[tokens.index("--entrypoint") + 1] == "echo"
    assert tokens[tokens.index(image_uri) + 1 :] == ["hello"]


@pytest.mark.skipif(os.name == "nt", reason="POSIX shell selection test")
def test_shell_command_prefers_bash(mocker):
    mocker.patch(
        "wandb.sdk.launch.runner.local_container.shutil.which",
        side_effect=lambda cmd: "/usr/bin/bash" if cmd == "bash" else None,
    )

    assert local_container._shell_command("echo hello") == [
        "/usr/bin/bash",
        "-c",
        "echo hello",
    ]


@pytest.mark.skipif(os.name == "nt", reason="POSIX shell selection test")
def test_shell_command_falls_back_to_sh(mocker):
    mocker.patch(
        "wandb.sdk.launch.runner.local_container.shutil.which",
        side_effect=lambda cmd: "/bin/sh" if cmd == "sh" else None,
    )

    assert local_container._shell_command("echo hello") == [
        "/bin/sh",
        "-c",
        "echo hello",
    ]


@pytest.mark.skipif(os.name == "nt", reason="POSIX shell selection test")
def test_shell_command_raises_when_no_shell(mocker):
    mocker.patch(
        "wandb.sdk.launch.runner.local_container.shutil.which",
        return_value=None,
    )

    with pytest.raises(LaunchError, match="no compatible shell found"):
        local_container._shell_command("echo hello")


def test_shell_command_uses_cmd_on_windows(mocker):
    mocker.patch("wandb.sdk.launch.runner.local_container.os.name", "nt")
    mock_which = mocker.patch("wandb.sdk.launch.runner.local_container.shutil.which")

    assert local_container._shell_command("echo hello") == ["cmd", "/C", "echo hello"]
    mock_which.assert_not_called()


def test_get_docker_command_quotes_user_controlled_args_for_shell():
    payload = "; echo HACKED > /tmp/wandb-poc-cmd-injection; #"

    command = local_container.get_docker_command(
        "test-image",
        {},
        entry_cmd=[payload, payload],
        additional_args=[payload],
    )

    split_command = shlex.split(" ".join(command))
    assert split_command[split_command.index("--entrypoint") + 1] == payload
    assert split_command[-2:] == [payload, payload]


def test_local_container_rejects_unsafe_resource_args(mock_launch_project, test_api):
    docker_args = {"privileged": True}
    mock_launch_project.fill_macros.return_value = {"local-container": docker_args}
    mock_launch_project.job_base_image = None
    runner = LocalContainerRunner(
        test_api, {"SYNCHRONOUS": False}, MagicMock(), MagicMock()
    )

    with pytest.raises(
        LaunchError,
        match="Unsupported resource_args.local-container option 'privileged'",
    ):
        runner._populate_docker_args(mock_launch_project, "test-image")


def test_local_container_rejects_value_smuggling(mock_launch_project, test_api):
    docker_args = {"memory": {"x": "y"}}
    mock_launch_project.fill_macros.return_value = {"local-container": docker_args}
    mock_launch_project.job_base_image = None
    runner = LocalContainerRunner(
        test_api, {"SYNCHRONOUS": False}, MagicMock(), MagicMock()
    )

    with pytest.raises(LaunchError, match="must be a single string or numeric value"):
        runner._populate_docker_args(mock_launch_project, "test-image")


def test_local_container_allows_safe_resource_args(mock_launch_project, test_api):
    docker_args = {
        "cpu": 2,
        "env": ["FOO=bar"],
        "memory": "2g",
        "workdir": "/workspace",
    }
    mock_launch_project.fill_macros.return_value = {"local-container": docker_args}
    mock_launch_project.job_base_image = None
    runner = LocalContainerRunner(
        test_api, {"SYNCHRONOUS": False}, MagicMock(), MagicMock()
    )

    assert (
        runner._populate_docker_args(mock_launch_project, "test-image") == docker_args
    )


def test_populate_docker_args_does_not_mutate_submitter_resource_args(
    mock_launch_project, test_api
):
    docker_args = {"command": "echo hello world"}
    mock_launch_project.fill_macros.return_value = {"local-container": docker_args}
    mock_launch_project.job_base_image = "test-base-image"
    mock_launch_project.resolved_working_dir = "/mnt/wandb"
    test_api.settings = {"base_url": "http://localhost:8080"}
    runner = LocalContainerRunner(
        test_api, {"SYNCHRONOUS": False}, MagicMock(), MagicMock()
    )

    first = runner._populate_docker_args(mock_launch_project, "test-image")
    second = runner._populate_docker_args(mock_launch_project, "test-image")

    network_arg = "net" if local_container.sys.platform == "win32" else "network"
    mount_string = f"{mock_launch_project.project_dir}:{local_container.CODE_MOUNT_DIR}"
    for populated_args in (first, second):
        assert populated_args["command"] == "echo hello world"
        assert populated_args[network_arg] == "host"
        if local_container.sys.platform in ("linux", "linux2"):
            assert populated_args["add-host"] == "host.docker.internal:host-gateway"
        assert populated_args["volume"] == [mount_string]
        assert populated_args["workdir"] == "/mnt/wandb"

    assert first["volume"] is not second["volume"]
    assert docker_args == {"command": "echo hello world"}
    for injected_arg in ("network", "net", "add-host", "volume", "workdir"):
        assert injected_arg not in docker_args


def test_get_docker_command_serializes_allowed_values():
    command = local_container.get_docker_command(
        "test-image",
        {},
        docker_args={"cpu": 2, "memory": "2g", "env": ["FOO=bar", "BAZ=qux"]},
    )
    joined = " ".join(command)
    assert "--cpu 2" in joined
    assert "--memory 2g" in joined
    # Each list item becomes its own `--env value`; no item is dropped or merged.
    assert joined.count("--env") == 2
    assert "--env FOO=bar" in joined
    assert "--env BAZ=qux" in joined


def test_get_docker_command_rejects_mapping_values():
    with pytest.raises(LaunchError, match="mapping values are not supported"):
        local_container.get_docker_command(
            "test-image", {}, docker_args={"label": {"a": "b"}}
        )


@pytest.mark.asyncio
@pytest.mark.skipif(os.name == "nt", reason="POSIX shell selection test")
async def test_local_container_runner_uses_sh_when_bash_missing(
    mock_launch_project,
    test_settings,
    mock_pull_docker_image,
    test_api,
    mock_popen,
    mocker,
):
    """Verify runner interface works when bash is unavailable."""
    mocker.patch(
        "wandb.sdk.launch.runner.local_container.shutil.which",
        side_effect=lambda cmd: "/bin/sh" if cmd == "sh" else None,
    )
    runner = LocalContainerRunner(
        test_api, {"SYNCHRONOUS": True}, MagicMock(), MagicMock()
    )
    image_uri = "test-image-uri"
    mock_launch_project.docker_image = image_uri

    await runner.run(mock_launch_project, image_uri)

    command = mock_popen.call_args[0][0]
    assert len(command) == 3, "Expected [shell, '-c', command]"
    assert os.path.basename(command[0]) == "sh"
    assert command[1] == "-c"
    assert "echo hello world" in command[2]


@pytest.mark.asyncio
@pytest.mark.skipif(os.name == "nt", reason="POSIX shell selection test")
async def test_local_container_runner_raises_when_no_compatible_shell(
    mock_launch_project,
    test_settings,
    mock_pull_docker_image,
    test_api,
    mock_popen,
    mocker,
):
    """Verify runner interface provides a clear error without bash/sh."""
    mocker.patch(
        "wandb.sdk.launch.runner.local_container.shutil.which",
        return_value=None,
    )
    runner = LocalContainerRunner(
        test_api, {"SYNCHRONOUS": True}, MagicMock(), MagicMock()
    )
    image_uri = "test-image-uri"
    mock_launch_project.docker_image = image_uri

    with pytest.raises(LaunchError, match="no compatible shell found"):
        await runner.run(mock_launch_project, image_uri)
