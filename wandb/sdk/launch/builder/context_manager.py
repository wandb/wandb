import logging
import os
import shutil
import tempfile

from wandb.sdk.launch._project_spec import LaunchProject
from wandb.sdk.launch.builder.build import image_tag_from_dockerfile_and_source
from wandb.sdk.launch.errors import LaunchError
from wandb.sdk.launch.utils import (
    ensure_path_within,
    get_current_python_version,
    get_python_build_version,
    prepare_file_destination,
)
from wandb.sdk.lib.paths import StrPath

from .build import (
    _WANDB_DOCKERFILE_NAME,
    get_base_setup,
    get_docker_user,
    get_entrypoint_setup,
    get_requirements_section,
    get_user_setup,
)
from .templates.dockerfile import DOCKERFILE_TEMPLATE

_logger = logging.getLogger(__name__)


class BuildContextManager:
    """Creates a build context for a container image from job source code.

    The dockerfile and build context may be specified by the job itself. If not,
    the behavior for creating the build context is as follows:

    - If a Dockerfile.wandb is found adjacent to the entrypoint, the directory
        containing the entrypoint is used as the build context and Dockerfile.wandb
        is used as the Dockerfile.

    - If `override_dockerfile` is set on the LaunchProject, the directory
        containing the Dockerfile is used as the build context and the Dockerfile
        is used as the Dockerfile. `override_dockerfile` can be set in a launch
        spec via the `-D` flag to `wandb launch` or in the `overrides` section
        of the launch drawer.

    - If no dockerfile is set, a Dockerfile is generated from the job's
        requirements and entrypoint.
    """

    def __init__(self, launch_project: LaunchProject):
        """Initialize a BuildContextManager.

        Arguments:
            launch_project: The launch project.
        """
        self._launch_project = launch_project
        assert self._launch_project.project_dir is not None
        self._directory = tempfile.mkdtemp()

    def _stage_dockerfile(self, contents: str) -> None:
        """Write the Dockerfile the builder uses as a regular file in the context."""
        path = prepare_file_destination(self._directory, _WANDB_DOCKERFILE_NAME)
        with open(path, "w") as f:
            f.write(contents)

    def _check_builder_inputs(self) -> None:
        """Reject symlinks that the builder would follow out of the context."""
        for name in (
            ".dockerignore",
            f"{_WANDB_DOCKERFILE_NAME}.dockerignore",
            f"{_WANDB_DOCKERFILE_NAME}.rego",
        ):
            path = os.path.join(self._directory, name)
            if os.path.lexists(path):
                ensure_path_within(self._directory, path)

    def _context_with_dockerfile(
        self,
        context_dir: StrPath,
        dockerfile_path: StrPath,
    ) -> tuple[str, str]:
        """Copy `context_dir` into the build context and stage the Dockerfile.

        The image tag is computed from the same Dockerfile contents that are
        staged for the builder.
        """
        with open(dockerfile_path) as f:
            contents = f.read()
        shutil.copytree(
            context_dir,
            self._directory,
            symlinks=True,
            dirs_exist_ok=True,
            ignore=shutil.ignore_patterns("fsmonitor--daemon.ipc"),
        )
        self._stage_dockerfile(contents)
        self._check_builder_inputs()
        return self._directory, image_tag_from_dockerfile_and_source(
            self._launch_project, contents
        )

    def _generate_dockerfile(self, builder_type: str) -> str:
        """Generate a Dockerfile for the container image.

        Arguments:
            builder_type: The type of builder to use. One of "docker" or "kaniko".

        Returns:
            The contents of the Dockerfile.
        """
        launch_project = self._launch_project
        entry_point = (
            launch_project.override_entrypoint or launch_project.get_job_entry_point()
        )

        # get python versions truncated to major.minor to ensure image availability
        if launch_project.python_version:
            py_version, py_major = get_python_build_version(
                launch_project.python_version
            )
            runtime_path = prepare_file_destination(
                os.path.join(self._directory, "src"), "runtime.txt"
            )
            with open(runtime_path, "w") as fp:
                fp.write(f"python-{launch_project.python_version}")
        else:
            py_version, py_major = get_current_python_version()

        python_build_image = (
            f"python:{py_version}"  # use full python image for package installation
        )
        requirements_section = get_requirements_section(
            launch_project, self._directory, builder_type
        )
        # ----- stage 2: base -----
        python_base_setup = get_base_setup(launch_project, py_version, py_major)

        # set up user info
        username, userid = get_docker_user(launch_project, launch_project.resource)
        user_setup = get_user_setup(username, userid, launch_project.resource)
        workdir = f"/home/{username}"

        assert entry_point is not None
        entrypoint_section = get_entrypoint_setup(entry_point)

        dockerfile_contents = DOCKERFILE_TEMPLATE.format(
            py_build_image=python_build_image,
            requirements_section=requirements_section,
            base_setup=python_base_setup,
            uid=userid,
            user_setup=user_setup,
            workdir=workdir,
            entrypoint_section=entrypoint_section,
        )
        return dockerfile_contents

    def _use_in_image_script_path(self, original_path: str) -> None:
        """Point the entry points at the script's path inside the image.

        Used when the script's directory is the build context, so the script
        sits at the image's working directory root.
        """
        new_path = os.path.basename(original_path)
        job_entrypoint = self._launch_project.get_job_entry_point()
        if job_entrypoint is not None:
            job_entrypoint.update_entrypoint_path(new_path)
        # An entry point override that runs the same script needs the same
        # path inside the image; its arguments are kept as-is.
        override_entrypoint = self._launch_project.override_entrypoint
        if (
            override_entrypoint is not None
            and override_entrypoint is not job_entrypoint
        ):
            override_entrypoint.replace_script_path(original_path, new_path)

    def cleanup(self) -> None:
        """Remove the build context directory."""
        shutil.rmtree(self._directory, ignore_errors=True)

    def create_build_context(self, builder_type: str) -> tuple[str, str]:
        """Create the build context for the container image.

        The caller owns the build context directory and should call
        `cleanup()` once it is no longer needed, including when this raises.

        Returns:
            A pair of str: the path to the build context locally and the image
            tag computed from the Dockerfile.
        """
        entrypoint = (
            self._launch_project.get_job_entry_point()
            or self._launch_project.override_entrypoint
        )
        assert entrypoint is not None
        assert entrypoint.name is not None
        assert self._launch_project.project_dir is not None

        # we use that as the build context.
        project_dir = self._launch_project.project_dir
        build_context_root_dir = project_dir
        job_build_context = self._launch_project.job_build_context
        if job_build_context:
            full_path = ensure_path_within(
                project_dir, os.path.join(build_context_root_dir, job_build_context)
            )
            if not os.path.exists(full_path):
                raise LaunchError(f"Build context does not exist at {full_path}")
            build_context_root_dir = full_path

        # This is the case where the user specifies a Dockerfile to use.
        # We use the directory containing the Dockerfile as the build context.
        override_dockerfile = self._launch_project.override_dockerfile
        if override_dockerfile:
            full_path = ensure_path_within(
                project_dir, os.path.join(build_context_root_dir, override_dockerfile)
            )
            if not os.path.exists(full_path):
                raise LaunchError(f"Dockerfile does not exist at {full_path}")
            return self._context_with_dockerfile(build_context_root_dir, full_path)

        # If the job specifies a Dockerfile, we use that as the Dockerfile.
        job_dockerfile = self._launch_project.job_dockerfile
        if job_dockerfile:
            dockerfile_path = ensure_path_within(
                project_dir, os.path.join(build_context_root_dir, job_dockerfile)
            )
            if not os.path.exists(dockerfile_path):
                raise LaunchError(f"Dockerfile does not exist at {dockerfile_path}")
            return self._context_with_dockerfile(
                build_context_root_dir, dockerfile_path
            )

        # This is the case where we find Dockerfile.wandb adjacent to the
        # entrypoint. We use the entrypoint directory as the build context.
        entrypoint_dir = os.path.dirname(entrypoint.name)
        if entrypoint_dir:
            path = os.path.join(
                build_context_root_dir,
                entrypoint_dir,
                _WANDB_DOCKERFILE_NAME,
            )
        else:
            path = os.path.join(build_context_root_dir, _WANDB_DOCKERFILE_NAME)
        if os.path.exists(
            path
        ):  # We found a Dockerfile.wandb adjacent to the entrypoint.
            context_dir = ensure_path_within(project_dir, os.path.dirname(path))
            ensure_path_within(project_dir, path)
            result = self._context_with_dockerfile(context_dir, path)
            # TODO: remove this once we make things more explicit for users
            if entrypoint_dir:
                self._use_in_image_script_path(entrypoint.name)
            return result

        # This is the case where we use our own Dockerfile template. We move
        # the user code into a src directory in the build context.
        # Only this path uses the Python version, so validate it here, before
        # it is written to runtime.txt or the Dockerfile.
        if self._launch_project.python_version:
            get_python_build_version(self._launch_project.python_version)
        dst_path = os.path.join(self._directory, "src")
        assert self._launch_project.project_dir is not None
        shutil.copytree(
            src=self._launch_project.project_dir,
            dst=dst_path,
            symlinks=True,
            ignore=shutil.ignore_patterns("fsmonitor--daemon.ipc"),
        )
        shutil.copy(
            os.path.join(os.path.dirname(__file__), "templates", "_wandb_bootstrap.py"),
            os.path.join(self._directory),
        )
        # TODO: we likely don't need to pass the whole git repo into the container
        # with open(os.path.join(directory, ".dockerignore"), "w") as f:
        #    f.write("**/.git")
        docker_file_contents = self._generate_dockerfile(builder_type=builder_type)
        self._stage_dockerfile(docker_file_contents)
        image_tag = image_tag_from_dockerfile_and_source(
            self._launch_project, docker_file_contents
        )
        return self._directory, image_tag
