import os
from unittest.mock import MagicMock

import pytest
from wandb.sdk.launch._project_spec import LaunchProject, LaunchSource
from wandb.sdk.launch.errors import LaunchError


def test_project_build_required():
    mock_args = {
        "job": "mock-test-entity/mock-test-project/mock-test-job:v0",
        "api": MagicMock(),
        "launch_spec": {},
        "target_entity": "mock-test-entity",
        "target_project": "mock-test-project",
        "docker_config": {},
        "overrides": {},
        "git_info": {},
        "resource": "local-container",
        "resource_args": {},
        "uri": None,
        "name": None,
        "run_id": None,
    }
    project = LaunchProject(**mock_args)

    assert project.build_required() is False

    mock_args.update(
        {"job": None, "docker_config": {"docker_image": "mock-test-image:v0"}}
    )
    project = LaunchProject(**mock_args)
    assert project.build_required() is True


# TODO: parameterize to test other sources
def test_project_image_source_string():
    job_name = "mock-test-entity/mock-test-project/mock-test-job"
    job_version = 0
    mock_args = {
        "job": "mock-test-entity/mock-test-project/mock-test-job:v0",
        "api": MagicMock(),
        "launch_spec": {},
        "target_entity": "mock-test-entity",
        "target_project": "mock-test-project",
        "docker_config": {},
        "overrides": {},
        "git_info": {},
        "resource": "local-container",
        "resource_args": {},
        "uri": None,
        "name": None,
        "run_id": None,
    }

    project = LaunchProject(**mock_args)
    project._job_artifact = MagicMock()
    project._job_artifact.name = job_name
    project._job_artifact.version = job_version
    assert project.get_image_source_string() == f"{job_name}:v{job_version}"


def test_project_fill_macros():
    """Test that macros are substituted correctly."""
    os.environ["CUDA_VISIBLE_DEVICES"] = "0,1,2,3"
    project = LaunchProject(
        job="mock-test-entity/mock-test-project/mock-test-job:v0",
        api=MagicMock(),
        launch_spec={"author": "test-user"},
        target_entity="mock-test-entity",
        target_project="mock-test-project",
        docker_config={},
        overrides={},
        git_info={},
        resource="local-container",
        resource_args={
            "kubernetes": {
                "labels": [
                    {"key": "wandb-project", "value": "${project_name}"},
                    {"key": "wandb-entity", "value": "${entity_name}"},
                    {"key": "wandb-author", "value": "${author}"},
                ],
                "jobName": "launch-job-${run_id}",
                "gpus": "${CUDA_VISIBLE_DEVICES}",
                "image": "${image_uri}",
            }
        },
        uri=None,
        name=None,
        run_id="my-run-id",
    )
    resource_args = project.fill_macros("my-custom-image")
    assert resource_args["kubernetes"]["labels"] == [
        {"key": "wandb-project", "value": "mock-test-project"},
        {"key": "wandb-entity", "value": "mock-test-entity"},
        {"key": "wandb-author", "value": "test-user"},
    ]
    assert resource_args["kubernetes"]["jobName"] == "launch-job-my-run-id"
    assert resource_args["kubernetes"]["gpus"] == "0,1,2,3"
    assert resource_args["kubernetes"]["image"] == "my-custom-image"


def test_project_fetch_and_validate_project_job():
    mock_args = {
        "uri": None,
        "job": "mock-test-entity/mock-test-project/mock-test-job:v0",
        "api": MagicMock(),
        "launch_spec": {},
        "target_entity": "mock-test-entity",
        "target_project": "mock-test-project",
        "docker_config": {},
        "overrides": {},
        "git_info": {},
        "resource": "local-container",
        "resource_args": {},
        "name": None,
        "run_id": None,
    }
    project = LaunchProject(**mock_args)
    project._fetch_job = MagicMock()
    project.fetch_and_validate_project()
    assert project._fetch_job.called


def test_project_fetch_and_validate_project_docker_image():
    mock_args = {
        "job": None,
        "api": MagicMock(),
        "launch_spec": {"image_uri": "mock-test-image:v0"},
        "target_entity": "mock-test-entity",
        "target_project": "mock-test-project",
        "docker_config": {},
        "overrides": {},
        "git_info": {},
        "resource": "local-container",
        "resource_args": {},
        "uri": None,
        "name": None,
        "run_id": None,
    }
    project = LaunchProject(**mock_args)
    project._fetch_job = MagicMock()
    project.fetch_and_validate_project()

    project._fetch_job.assert_not_called()


def test_project_parse_existing_requirements(mocker, tmp_path):
    mocker.termwarn = MagicMock()
    mocker.patch("wandb.termwarn", mocker.termwarn)
    mock_args = {
        "job": None,
        "api": MagicMock(),
        "launch_spec": {"image_uri": "mock-test-image:v0"},
        "target_entity": "mock-test-entity",
        "target_project": "mock-test-project",
        "docker_config": {},
        "overrides": {},
        "git_info": {},
        "resource": "local-container",
        "resource_args": {},
        "uri": None,
        "name": None,
        "run_id": None,
    }
    project = LaunchProject(**mock_args)
    project.project_dir = tmp_path
    (tmp_path / "requirements.txt").write_text("mock-requirement")
    assert (
        # Trailing space in the expected string is intentional.
        project.parse_existing_requirements() == "WANDB_ONLY_INCLUDE=mock-requirement "
    )
    warn_msg = mocker.termwarn.call_args.args[0]
    assert "wandb is not present in requirements.txt." in warn_msg

    # Test with wandb in requirements
    mocker.termwarn.reset_mock()
    (tmp_path / "requirements.txt").write_text("\nwandb")
    project.parse_existing_requirements()
    mocker.termwarn.assert_not_called()


@pytest.fixture
def mock_project_args():
    return {
        "job": None,
        "api": MagicMock(),
        "launch_spec": {"author": "mock-author"},
        "target_entity": "mock-test-entity",
        "target_project": "mock-test-project",
        "docker_config": {"docker_image": "mock-test-image:v0"},
        "overrides": {},
        "git_info": {},
        "resource": "local-container",
        "resource_args": {},
        "uri": None,
        "name": None,
        "run_id": None,
        "sweep_id": "mock-sweep-id",
    }


@pytest.mark.parametrize("accelerator_key", ["accelerator", "cuda"])
def test_project_rejects_non_string_accelerator_base_image(
    mock_project_args, accelerator_key
):
    mock_project_args["resource_args"] = {
        "local-container": {
            "builder": {
                accelerator_key: {"base_image": 123},
            }
        }
    }

    with pytest.raises(
        LaunchError,
        match=(
            "Expected builder\\."
            f"{accelerator_key}\\.base_image to be a string Docker image "
            "reference, got int\\."
        ),
    ):
        LaunchProject(**mock_project_args)


@pytest.mark.parametrize("accelerator_key", ["accelerator", "cuda"])
def test_project_sets_string_accelerator_base_image(mock_project_args, accelerator_key):
    mock_project_args["resource_args"] = {
        "local-container": {
            "builder": {
                accelerator_key: {"base_image": "ubuntu:22.04"},
            }
        }
    }

    project = LaunchProject(**mock_project_args)

    assert project.accelerator_base_image == "ubuntu:22.04"


def test_project_rejects_invalid_python_version(mock_project_args):
    mock_project_args["launch_spec"]["python_version"] = (
        "3.10\nRUN touch /tmp/runtime_injected\n#"
    )

    with pytest.raises(LaunchError, match="Invalid Python version"):
        LaunchProject(**mock_project_args)


def test_project_sets_valid_python_version(mock_project_args):
    mock_project_args["launch_spec"]["python_version"] = "3.12"

    project = LaunchProject(**mock_project_args)

    assert project.python_version == "3.12"


def test_project_parse_existing_requirements_invalid_requirement(
    tmp_path,
    mock_project_args,
    wandb_caplog,
):
    project = LaunchProject(**mock_project_args)
    project.project_dir = tmp_path
    (tmp_path / "requirements.txt").write_text("invalid requirement")

    project.parse_existing_requirements()

    assert "Unable to parse line" in wandb_caplog.text


def test_get_env_vars_dict(mock_project_args, test_api):
    """Test that env vars are correctly set from a launch project."""
    project = LaunchProject(**mock_project_args)
    project._queue_name = "mock-queue"
    project._queue_entity = "mock-test-entity"
    project._run_queue_item_id = "mock-queue-item-id"

    env_vars = project.get_env_vars_dict(test_api, 512)
    run_id = env_vars.pop("WANDB_RUN_ID")
    assert len(run_id) == 8
    assert env_vars == {
        "WANDB_API_KEY": test_api.api_key,
        "WANDB_ARTIFACTS": "{}",
        "WANDB_BASE_URL": test_api.settings["base_url"],
        "WANDB_CONFIG": "{}",
        "WANDB_DOCKER": "mock-test-image:v0",
        "WANDB_ENTITY": "mock-test-entity",
        "WANDB_LAUNCH": "True",
        "WANDB_LAUNCH_FILE_OVERRIDES": "{}",
        "WANDB_LAUNCH_QUEUE_ENTITY": "mock-test-entity",
        "WANDB_LAUNCH_QUEUE_NAME": "mock-queue",
        "WANDB_LAUNCH_TRACE_ID": "mock-queue-item-id",
        "WANDB_PROJECT": "mock-test-project",
        "WANDB_SWEEP_ID": "mock-sweep-id",
        "WANDB_USERNAME": "mock-author",
    }


def test_get_env_vars_dict_with_low_max_length(mock_project_args, test_api):
    """Test that we break config over multiple env vars when it exceeds the max length."""
    project = LaunchProject(**mock_project_args)
    project.override_config = {
        "learning_rate": 0.01,
        "batch_size": 32,
    }

    env_vars = project.get_env_vars_dict(test_api, 12)
    run_id = env_vars.pop("WANDB_RUN_ID")

    assert len(run_id) == 8
    assert env_vars == {
        "WANDB_API_KEY": test_api.api_key,
        "WANDB_ARTIFACTS": "{}",
        "WANDB_BASE_URL": test_api.settings["base_url"],
        "WANDB_CONFIG_0": '{"learning_r',
        "WANDB_CONFIG_1": 'ate": 0.01, ',
        "WANDB_CONFIG_2": '"batch_size"',
        "WANDB_CONFIG_3": ": 32}",
        "WANDB_DOCKER": "mock-test-image:v0",
        "WANDB_ENTITY": "mock-test-entity",
        "WANDB_LAUNCH": "True",
        "WANDB_LAUNCH_FILE_OVERRIDES": "{}",
        "WANDB_PROJECT": "mock-test-project",
        "WANDB_SWEEP_ID": "mock-sweep-id",
        "WANDB_USERNAME": "mock-author",
    }


def test_init_source_placeholder_uri(mock_project_args):
    """Test that the source placeholder URI is correctly initialized."""
    mock_project_args["uri"] = "placeholder-uri"
    project_1 = LaunchProject(**mock_project_args)
    assert project_1.source == LaunchSource.DOCKER
    mock_project_args["docker_config"] = {}
    project_2 = LaunchProject(**mock_project_args)
    assert project_2.source == LaunchSource.SCHEDULER


@pytest.mark.parametrize(
    "user_id,expected",
    [
        (1000, 1000),
        ("1000", 1000),
        (1, 1),
        ("0001000", 1000),
        (2**31 - 1, 2**31 - 1),
        (str(2**31 - 1), 2**31 - 1),
        (None, None),
    ],
)
def test_project_accepts_numeric_docker_user_id(mock_project_args, user_id, expected):
    mock_project_args["docker_config"] = {"user_id": user_id}

    project = LaunchProject(**mock_project_args)

    assert project.docker_user_id == expected


def test_project_normalizes_int_subclass_docker_user_id(mock_project_args):
    class CustomInt(int):
        def __format__(self, spec):
            return "1000\nRUN touch /tmp/DOCKERFILE_INJECTED"

    mock_project_args["docker_config"] = {"user_id": CustomInt(1000)}

    project = LaunchProject(**mock_project_args)

    assert type(project.docker_user_id) is int
    assert f"{project.docker_user_id}" == "1000"


def test_project_defaults_docker_user_id(mock_project_args):
    project = LaunchProject(**mock_project_args)

    assert project.docker_user_id == 1000


@pytest.mark.parametrize(
    "user_id",
    [
        "0; true #\nRUN touch /tmp/DOCKERFILE_INJECTED_005\n#",
        "1000\n",
        "1000\r",
        " 1000",
        "10 00",
        "",
        "-1",
        "١٠٠٠",  # non-ASCII digits
        -1,
        0,  # root
        "0",
        "000",
        2**31,
        str(2**31),
        "1" * 11,
        pytest.param("9" * 5000, id="digit-string-over-int-limit"),
        pytest.param(10**5000, id="int-too-large-for-repr"),
        True,
        1000.0,
        [1000],
    ],
)
def test_project_rejects_invalid_docker_user_id(mock_project_args, user_id):
    mock_project_args["docker_config"] = {"user_id": user_id}

    with pytest.raises(LaunchError) as exc_info:
        LaunchProject(**mock_project_args)

    # The message must not include the rejected value.
    assert str(exc_info.value) == (
        "Invalid docker.user_id. Expected an integer from 1 to 2147483647."
    )
