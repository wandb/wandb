import os
import pathlib
import random

import pytest
from wandb.docker import DockerError
from wandb.sdk.launch.errors import LaunchError
from wandb.sdk.launch.runner.local_container import get_docker_command
from wandb.sdk.launch.utils import (
    apply_patch,
    convert_jupyter_notebook_to_script,
    diff_pip_requirements,
    ensure_path_within,
    get_python_build_version,
    load_wandb_config,
    macro_sub,
    make_k8s_label_safe,
    parse_wandb_uri,
    prepare_file_destination,
    pull_docker_image,
    recursive_macro_sub,
    sanitize_identifiers_for_k8s,
    validate_kubernetes_resource_args,
    validate_launch_resource_args,
    validate_launch_spec_source,
    validate_local_container_resource_args,
    yield_containers,
)


@pytest.mark.parametrize(
    "resource_args,error",
    [
        ({"kubernetes": {"hostPID": True}}, "'hostPID'"),
        (
            {"local-container": {"privileged": True}},
            "Unsupported resource_args.local-container option",
        ),
    ],
)
def test_validate_launch_resource_args_secure_mode_validates_supported_runners(
    resource_args, error
):
    with pytest.raises(LaunchError, match=error):
        validate_launch_resource_args(resource_args, secure_mode=True)


@pytest.mark.parametrize(
    "env, desired",
    [
        # Case 1; single key in single env var
        ({"WANDB_CONFIG": '{"foo": "bar"}'}, {"foo": "bar"}),
        # Case 2: multiple keys in single env var
        (
            {"WANDB_CONFIG": '{"foo": "bar", "baz": {"qux": "quux"}}'},
            {"foo": "bar", "baz": {"qux": "quux"}},
        ),
        # Case 3: multiple env vars, single key
        (
            {"WANDB_CONFIG_0": '{"foo":', "WANDB_CONFIG_1": '"bar"}'},
            {"foo": "bar"},
        ),
        # Case 4: nested, multiple config keys in multiple env vars
        (
            {
                "WANDB_CONFIG_0": '{"foo":',
                "WANDB_CONFIG_1": '"bar",',
                "WANDB_CONFIG_2": '"baz": {"qux": "quux"}}',
            },
            {"foo": "bar", "baz": {"qux": "quux"}},
        ),
    ],
)
def test_load_wandb_config(monkeypatch, env, desired):
    """Test that the wandb config is loaded correctly."""
    with monkeypatch.context() as m:
        for k, v in env.items():
            m.setenv(k, v)
        if desired is None:
            with pytest.raises(LaunchError):
                load_wandb_config()
        result = load_wandb_config()
        assert result.as_dict() == desired


def test_macro_sub():
    """Test that macros are substituted correctly."""
    string = """
    {
        "execute_image": "${wandb_image}",
        "gpu": "${wandb_gpu_count}",
        "memory": "${MY_ENV_VAR}",
        "env": {
            "WANDB_PROJECT": "${wandb_project}",
        },
    }
    """
    update_dict = {
        "wandb_image": "my-image",
        "wandb_gpu_count": "1",
        "MY_ENV_VAR": "1GB",
        "wandb_project": "test-project",
    }

    result = macro_sub(string, update_dict)
    desired = """
    {
        "execute_image": "my-image",
        "gpu": "1",
        "memory": "1GB",
        "env": {
            "WANDB_PROJECT": "test-project",
        },
    }
    """
    assert result == desired


def test_recursive_macro_sub():
    """Test that macros are substituted correctly."""
    blob = {
        "execute_image": "${wandb_image}",
        "gpu": "${wandb_gpu_count}",
        "memory": "${MY_ENV_VAR}",
        "env": [
            {"WANDB_PROJECT": "${wandb_project}"},
            {"MY_VAR": "${MY_ENV_VAR}"},
        ],
    }
    update_dict = {
        "wandb_image": "my-image",
        "wandb_gpu_count": "1",
        "MY_ENV_VAR": "1GB",
        "wandb_project": "test-project",
    }
    result = recursive_macro_sub(blob, update_dict)
    desired = {
        "execute_image": "my-image",
        "gpu": "1",
        "memory": "1GB",
        "env": [
            {"WANDB_PROJECT": "test-project"},
            {"MY_VAR": "1GB"},
        ],
    }
    assert result == desired


REQUIREMENT_FILE_BASIC: list[str] = [
    "package-one==1.0.0",
    "# This is a comment in requirements.txt",
    "package-two",
    "package-three>1.0.0",
]

REQUIREMENT_FILE_BASIC_2: list[str] = [
    "package-one==2.0.0",
    "package-two>=1.0.0",
    "package-three==0.0.9",
]

REQUIREMENT_FILE_GIT: list[str] = [
    "package-one==1.9.4",
    "git+https://github.com/path/to/package-two@41b95ec#egg=package-two",
]


def test_diff_pip_requirements():
    # Order in requirements file should not matter
    _shuffled = REQUIREMENT_FILE_BASIC.copy()
    random.shuffle(_shuffled)
    diff = diff_pip_requirements(REQUIREMENT_FILE_BASIC, _shuffled)
    assert not diff

    # Empty requirements file should parse fine, but appear in diff
    diff = diff_pip_requirements([], REQUIREMENT_FILE_BASIC)
    assert len(diff) == 3

    # Invalid requirements should throw LaunchError
    with pytest.raises(LaunchError):
        diff_pip_requirements(REQUIREMENT_FILE_BASIC, ["4$$%2=="])
    with pytest.raises(LaunchError):
        diff_pip_requirements(REQUIREMENT_FILE_BASIC, ["foo~~~~bar"])

    # Version mismatch should appear in diff
    diff = diff_pip_requirements(REQUIREMENT_FILE_BASIC, REQUIREMENT_FILE_BASIC_2)
    assert len(diff) == 3

    # Github package should parse fine, but appear in diff
    diff = diff_pip_requirements(REQUIREMENT_FILE_BASIC, REQUIREMENT_FILE_GIT)
    assert len(diff) == 3


def test_parse_wandb_uri_invalid_uri():
    with pytest.raises(LaunchError):
        parse_wandb_uri("invalid_uri")


def test_fail_pull_docker_image(mocker):
    mocker.patch(
        "wandb.sdk.launch.utils.docker.run",
        side_effect=DockerError("error", 1, b"", b""),
    )
    try:
        pull_docker_image("not an image")
    except LaunchError as e:
        assert "Docker server returned error" in str(e)


@pytest.mark.parametrize(
    "spec,valid",
    [
        # Case 1: Valid source
        ({"job": "entity/project/job:latest"}, True),
        # Case 2: Invalid source, job and docker image specified
        (
            {"job": "entity/project/job", "docker": {"docker_image": "hello-world"}},
            False,
        ),
        # Case 3: Invalid source, empty
        (
            {},
            False,
        ),
    ],
)
def test_validate_launch_spec_source(spec, valid):
    """Test that the source is validated correctly."""
    if valid:
        validate_launch_spec_source(spec)
    else:
        with pytest.raises(LaunchError):
            validate_launch_spec_source(spec)


@pytest.mark.parametrize(
    "pod_spec_patch,expected_field",
    [
        ({"hostPID": True}, "hostPID"),
        ({"hostIPC": True}, "hostIPC"),
        ({"hostNetwork": True}, "hostNetwork"),
        ({"shareProcessNamespace": True}, "shareProcessNamespace"),
        ({"hostUsers": True}, "hostUsers"),
        (
            {"volumes": [{"name": "host-root", "hostPath": {"path": "/"}}]},
            "hostPath",
        ),
        ({"serviceAccountName": "cluster-admin"}, "serviceAccountName"),
        # A submitter cannot use the deprecated alias to dodge the refusal.
        ({"serviceAccount": "cluster-admin"}, "serviceAccount"),
        ({"automountServiceAccountToken": True}, "automountServiceAccountToken"),
        # Pod-level securityContext is refused outright (agent injects its own).
        ({"securityContext": {"runAsUser": 0}}, "securityContext"),
        # Container-level securityContext is refused outright too, no matter the
        # value (privileged, capabilities, ...).
        (
            {"containers": [{"securityContext": {"privileged": True}}]},
            "securityContext",
        ),
        (
            {
                "containers": [
                    {"securityContext": {"capabilities": {"add": ["SYS_ADMIN"]}}}
                ]
            },
            "securityContext",
        ),
        # initContainers / ephemeralContainers are covered too.
        (
            {"initContainers": [{"securityContext": {"privileged": True}}]},
            "securityContext",
        ),
        (
            {"ephemeralContainers": [{"securityContext": {"privileged": True}}]},
            "securityContext",
        ),
        # hostPort binding is refused.
        (
            {"containers": [{"ports": [{"hostPort": 8080}]}]},
            "hostPort",
        ),
        # Bidirectional mount propagation can escape to the host mount namespace.
        (
            {
                "containers": [
                    {
                        "volumeMounts": [
                            {
                                "name": "x",
                                "mountPath": "/x",
                                "mountPropagation": "Bidirectional",
                            }
                        ]
                    }
                ]
            },
            "mountPropagation",
        ),
        # A projected service-account-token volume is refused.
        (
            {
                "volumes": [
                    {
                        "name": "kube-api",
                        "projected": {
                            "sources": [{"serviceAccountToken": {"path": "token"}}]
                        },
                    }
                ]
            },
            "serviceAccountToken",
        ),
    ],
)
def test_validate_kubernetes_resource_args_rejects_unsafe_pod_specs(
    pod_spec_patch, expected_field
):
    manifest = {
        "kind": "Job",
        "spec": {"template": {"spec": {"restartPolicy": "Never", **pod_spec_patch}}},
    }

    with pytest.raises(
        LaunchError,
        match=f"Unsafe resource_args.kubernetes option '{expected_field}'",
    ):
        validate_kubernetes_resource_args(manifest)


@pytest.mark.parametrize(
    "annotation_key",
    [
        "container.apparmor.security.beta.kubernetes.io/launch",
        "seccomp.security.alpha.kubernetes.io/pod",
    ],
)
def test_validate_kubernetes_resource_args_rejects_unconfined_annotations(
    annotation_key,
):
    manifest = {
        "spec": {
            "template": {
                "metadata": {"annotations": {annotation_key: "unconfined"}},
                "spec": {"containers": [{}]},
            }
        }
    }

    with pytest.raises(
        LaunchError,
        match="metadata.annotations",
    ):
        validate_kubernetes_resource_args(manifest)


def test_validate_kubernetes_resource_args_allows_benign_pod_spec():
    # A benign manifest with no submitter-managed security keys passes. The agent
    # injects the restricted securityContext itself, so submitters omit it.
    validate_kubernetes_resource_args(
        {
            "kind": "Job",
            "spec": {
                "template": {
                    "spec": {
                        "containers": [
                            {
                                "name": "main",
                                "resources": {"limits": {"cpu": "2"}},
                            }
                        ],
                        "volumes": [{"name": "scratch", "emptyDir": {}}],
                    }
                }
            },
        }
    )


@pytest.mark.parametrize(
    "raw_name",
    [
        "privileged",
        "privileged=true",
        "v",  # short alias for --volume
        "volume",
        "Volume",
        "p",  # short alias for --publish
        "pid",
        "userns",
        "cap-add",
        "cap_add",
        "capAdd",
        "device",
        "security-opt",
        "security_opt",
        "network",
        "net",
        "ipc",
        "sysctl",
        "add-host",
    ],
)
def test_validate_local_container_resource_args_rejects_unsafe_flags(raw_name):
    with pytest.raises(
        LaunchError,
        match="Unsupported resource_args.local-container option",
    ):
        validate_local_container_resource_args({raw_name: "anything"})


@pytest.mark.parametrize(
    "docker_args",
    [
        # Non-repeatable flag may not be a list (arity smuggling).
        {"cpus": ["2", "--privileged"]},
        # Mapping values are never allowed.
        {"memory": {"x": "y"}},
        # Bare boolean for a value-taking flag is rejected.
        {"cpu": True},
        # Repeatable flag with a non-scalar item is rejected.
        {"env": ["FOO=bar", {"x": "y"}]},
        # Repeatable flag with an empty list is rejected.
        {"env": []},
    ],
)
def test_validate_local_container_resource_args_rejects_bad_values(docker_args):
    with pytest.raises(LaunchError):
        validate_local_container_resource_args(docker_args)


def test_validate_local_container_resource_args_allows_safe_flags():
    validate_local_container_resource_args(
        {
            "cpu": 2,
            "memory": "2g",
            "gpus": "all",
            "env": ["FOO=bar", "BAZ=qux"],
            "ulimit": "nofile=1024:1024",
            "workdir": "/workspace",
        }
    )


@pytest.mark.parametrize(
    "pod_spec_patch",
    [
        # Only the dangerous (truthy) forms are refused; these benign forms must
        # not be over-blocked.
        {"hostUsers": False},
        {"containers": [{"ports": [{"hostPort": 0}]}]},
    ],
)
def test_validate_kubernetes_resource_args_allows_non_dangerous_values(pod_spec_patch):
    validate_kubernetes_resource_args(
        {
            "kind": "Job",
            "spec": {
                "template": {"spec": {"restartPolicy": "Never", **pod_spec_patch}}
            },
        }
    )


@pytest.mark.parametrize(
    "docker_args,flag,value",
    [
        ({"cpus": "--privileged"}, "--cpus", "--privileged"),
        ({"env": ["--privileged"]}, "--env", "--privileged"),
    ],
)
def test_get_docker_command_dash_token_is_consumed_as_value(docker_args, flag, value):
    # A dash-prefixed value token must be emitted as the VALUE of its allowed
    # flag (a single flag+value pair), never as a standalone docker option.
    validate_local_container_resource_args(docker_args)
    command = get_docker_command("test-image", {}, docker_args=docker_args)
    # The token only ever appears immediately after its flag.
    indices = [i for i, tok in enumerate(command) if tok == value]
    assert indices, f"{value} not found in {command}"
    for i in indices:
        assert command[i - 1] == flag


@pytest.mark.parametrize(
    "manifest, expected",
    [
        # Test containers key in manifest
        (
            {"containers": [{"name": "container-1"}, {"name": "container-2"}]},
            [{"name": "container-1"}, {"name": "container-2"}],
        ),
        # Test no containers key in manifest
        (
            {
                "config": {
                    "apiVersion": "networking.k8s.io/v1",
                    "kind": "NetworkPolicy",
                    "metadata": {
                        "labels": {
                            "wandb.ai/label-1": "launch-agent",
                        },
                        "name": "resource-policy-${entity_name}-${project_name}-${run_id}",
                    },
                    "spec": {
                        "egress": [],
                        "podSelector": {},
                    },
                }
            },
            [],
        ),
        # Test containers key nested in spec
        (
            {
                "config": {
                    "keyShouldBeIgnored": "apps/v1",
                    "spec": {
                        "keyShouldBeIgnored": 1,
                        "template": {
                            "metadata": {
                                "labels": {
                                    "wandw.ai/label-1": "launch-agent",
                                    "wandb.ai/label-2": "${run_id}",
                                }
                            },
                            "spec": {
                                "containers": [
                                    {
                                        "image": "nicholaspun/wandb-vllm-server:v16",
                                        "ports": [{"containerPort": 8000}],
                                        "resources": {
                                            "limits": {
                                                "cpu": "10",
                                                "memory": "20G",
                                                "nvidia.com/gpu": "1",
                                            },
                                        },
                                    }
                                ],
                                "nodeSelector": {
                                    "compute.coreweave.com/node-pool": "l40"
                                },
                            },
                        },
                    },
                },
                "name": "deployment",
            },
            [
                {
                    "image": "nicholaspun/wandb-vllm-server:v16",
                    "ports": [{"containerPort": 8000}],
                    "resources": {
                        "limits": {
                            "cpu": "10",
                            "memory": "20G",
                            "nvidia.com/gpu": "1",
                        },
                    },
                },
            ],
        ),
    ],
)
def test_yield_containers(manifest, expected):
    assert list(yield_containers(manifest)) == expected


def test_make_k8s_label_safe():
    assert make_k8s_label_safe("container-1") == "container-1"  # no change needed
    assert make_k8s_label_safe("container_1") == "container-1"  # underscores to dashes
    assert (
        make_k8s_label_safe("_container_1_") == "container-1"
    )  # leading and trailing underscores removed
    assert make_k8s_label_safe("container.1") == "container1"  # dots removed
    assert make_k8s_label_safe("./*?<>:|a") == "a"  # invalid symbols removed
    assert make_k8s_label_safe("ABC123") == "abc123"  # uppercase to lowercase

    # max length & edge cases
    assert make_k8s_label_safe("a" * 65) == "a" * 63
    assert (
        make_k8s_label_safe("_" + "a" * 61 + "_" + "a") == "a" * 61
    )  # trim underscores

    # Error cases
    with pytest.raises(LaunchError):
        make_k8s_label_safe("")  # empty string raises error

    with pytest.raises(LaunchError):
        make_k8s_label_safe("--" * 64)  # only dashes raises error


@pytest.mark.parametrize(
    "manifest, expected",
    [
        # Test name in root
        ({"name": "container_1"}, {"name": "container-1"}),
        # Test name in metadata
        ({"metadata": {"name": "container_1"}}, {"metadata": {"name": "container-1"}}),
        # Test name in container
        (
            {"containers": [{"name": "container_1"}]},
            {"containers": [{"name": "container-1"}]},
        ),
        # Test name in nested container
        (
            {"nested": {"containers": [{"name": "container_1"}]}},
            {"nested": {"containers": [{"name": "container-1"}]}},
        ),
        # Test name in nested dict
        ({"nested": {"name": "container_1"}}, {"nested": {"name": "container-1"}}),
        # Test name in nested list
        (
            {"nested": [{"name": "container_1"}]},
            {"nested": [{"name": "container-1"}]},
        ),
        # Test multiple names
        (
            {"name": "container_1", "nested": {"name": "container_2"}},
            {"name": "container-1", "nested": {"name": "container-2"}},
        ),
        # Test root is list
        (
            [{"name": "container_1"}, {"name": "container_2"}],
            [{"name": "container-1"}, {"name": "container-2"}],
        ),
        # Test case with lists of primitives
        (
            {
                "apiVersion": "networking.k8s.io/v1",
                "kind": "NetworkPolicy",
                "metadata": {
                    "name": "resource-policy_jobs_1234abc",
                    "labels": {
                        "wandb.ai/created-by": "launch-agent",
                        "wandb.ai/auxiliary-resource": "aux-jobs-1234abc",
                        "wandb.ai/run-id": "1234abc",
                    },
                },
                "spec": {
                    "policyTypes": ["Ingress"],
                    "podSelector": {
                        "matchLabels": {
                            "wandb.ai/run-id": "1234abc",
                            "wandb.ai/auxiliary-resource": "aux-jobs-1234abc",
                        }
                    },
                    "ingress": [
                        {
                            "from": [
                                {
                                    "podSelector": {
                                        "matchLabels": {"job-name": "jobs-1234abc"}
                                    }
                                }
                            ],
                            "ports": [{"port": 8000, "protocol": "TCP"}],
                        }
                    ],
                },
            },
            {
                "apiVersion": "networking.k8s.io/v1",
                "kind": "NetworkPolicy",
                "metadata": {
                    "name": "resource-policy-jobs-1234abc",
                    "labels": {
                        "wandb.ai/created-by": "launch-agent",
                        "wandb.ai/auxiliary-resource": "aux-jobs-1234abc",
                        "wandb.ai/run-id": "1234abc",
                    },
                },
                "spec": {
                    "policyTypes": ["Ingress"],
                    "podSelector": {
                        "matchLabels": {
                            "wandb.ai/run-id": "1234abc",
                            "wandb.ai/auxiliary-resource": "aux-jobs-1234abc",
                        }
                    },
                    "ingress": [
                        {
                            "from": [
                                {
                                    "podSelector": {
                                        "matchLabels": {"job-name": "jobs-1234abc"}
                                    }
                                }
                            ],
                            "ports": [{"port": 8000, "protocol": "TCP"}],
                        }
                    ],
                },
            },
        ),
    ],
)
def test_sanitize_identifiers_for_k8s(manifest, expected):
    sanitize_identifiers_for_k8s(manifest)
    assert manifest == expected


@pytest.mark.parametrize(
    "version, expected",
    [
        ("3.8", ("3.8", "3")),
        ("3.10", ("3.10", "3")),
        ("3.12.4", ("3.12", "3")),
        ("3.13.10", ("3.13", "3")),
        ("3.13.0rc2", ("3.13", "3")),
        ("3.12.0+", ("3.12", "3")),
        ("3.12.0-dev", ("3.12", "3")),
    ],
)
def test_get_python_build_version_truncates(version, expected):
    assert get_python_build_version(version) == expected


@pytest.mark.parametrize(
    "version",
    [
        "3.10\nRUN touch /tmp/runtime_injected\n#",
        "3\nRUN touch /tmp/runtime_injected\n#.12",
        "3.10.1\nRUN touch /tmp/runtime_injected",
        "3.10\n",
        "3.10\r",
        " 3.10",
        "3.10 ",
        "3",
        "3.",
        "3.10-slim",
        "3.10;id",
        "CPython 3.11.11",
        "python-3.10",
        "\u0663.\u0661\u0660",  # non-ASCII digits
        3.1,
        310,
        ["3.10"],
    ],
)
def test_get_python_build_version_rejects(version):
    with pytest.raises(LaunchError, match="Invalid Python version"):
        get_python_build_version(version)


@pytest.mark.parametrize(
    "relpath, symlink_to, inside",
    [
        ("sub/file", None, True),
        ("link", "sub/file", True),
        ("../outside", None, False),
        ("{outside}", None, False),
        ("link", "{outside}", False),
        ("link", "{outside}-missing", False),
    ],
)
def test_ensure_path_within(tmp_path, relpath, symlink_to, inside):
    root, outside = tmp_path / "root", tmp_path / "outside"
    (root / "sub").mkdir(parents=True)
    (root / "sub" / "file").touch()
    outside.touch()
    if symlink_to:
        (root / "link").symlink_to(symlink_to.format(outside=outside))
    path = str(root / relpath.format(outside=outside))

    if inside:
        assert ensure_path_within(str(root), path) == pathlib.Path(path)
    else:
        with pytest.raises(LaunchError, match="resolves outside of"):
            ensure_path_within(str(root), path)


@pytest.mark.parametrize(
    "name, setup, error",
    [
        ("file", "link_to_outside_file", None),
        ("file", "directory", "found a directory"),
        ("sub/file", "parent_link_to_outside_dir", "resolves outside of"),
    ],
)
def test_prepare_file_destination(tmp_path, name, setup, error):
    root, outside = tmp_path / "root", tmp_path / "outside"
    root.mkdir()
    outside.mkdir()
    (outside / "file").write_text("original")
    if setup == "link_to_outside_file":
        (root / "file").symlink_to(outside / "file")
    elif setup == "directory":
        (root / "file").mkdir()
    else:
        (root / "sub").symlink_to(outside)

    if error:
        with pytest.raises(LaunchError, match=error):
            prepare_file_destination(str(root), name)
    else:
        path = prepare_file_destination(str(root), name)
        assert path == root / name and not os.path.lexists(path)
    assert (outside / "file").read_text() == "original"


def test_apply_patch_does_not_write_through_symlink(mocker, tmp_path):
    mocker.patch("wandb.sdk.launch.utils.subprocess.check_call")
    outside = tmp_path / "outside"
    outside.write_text("original")
    project = tmp_path / "project"
    project.mkdir()
    (project / "diff.patch").symlink_to(outside)

    apply_patch("patch contents", str(project))

    assert outside.read_text() == "original"
    assert (project / "diff.patch").read_text() == "patch contents"


def test_convert_notebook_does_not_write_through_symlink(tmp_path):
    import nbformat

    outside = tmp_path / "outside"
    outside.write_text("original")
    project = tmp_path / "project"
    project.mkdir()
    notebook = nbformat.v4.new_notebook(cells=[nbformat.v4.new_code_cell("x = 1")])
    (project / "nb.ipynb").write_text(nbformat.writes(notebook))
    (project / "nb.py").symlink_to(outside)

    assert convert_jupyter_notebook_to_script("nb.ipynb", str(project)) == "nb.py"
    assert outside.read_text() == "original"
    assert "x = 1" in (project / "nb.py").read_text()
