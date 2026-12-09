from __future__ import annotations

import json
import logging
import os
import pathlib
import platform
import re
import shutil
import socket
import sys
import traceback
from collections.abc import Callable, Sequence
from copy import deepcopy
from datetime import datetime
from typing import Any, Literal
from urllib.parse import quote, unquote

from google.protobuf.wrappers_pb2 import BoolValue, DoubleValue, Int32Value, StringValue
from pydantic import (
    BaseModel,
    ConfigDict,
    Field,
    ModelWrapValidatorHandler,
    ValidationInfo,
)
from typing_extensions import Self, override

import wandb
from wandb import env, util
from wandb._pydantic import (
    AliasChoices,
    ValidationError,
    computed_field,
    field_validator,
    model_validator,
)
from wandb.errors import UsageError
from wandb.proto import wandb_settings_pb2
from wandb.sdk.lib import deprecation, settings_file, urls

from .lib import filesystem, ipython
from .lib.run_moment import RunMoment


def _path_convert(*args: str) -> str:
    """Join path and apply os.path.expanduser to it."""
    return os.path.expanduser(os.path.join(*args))


CLIENT_ONLY_SETTINGS = (
    "anonymous",
    "app_url_override",
    "backup_sync_dir_fn",
    "capture_loggers",
    "files_dir",
    "finish_timeout_raises",
    "max_end_of_run_history_metrics",
    "max_end_of_run_summary_metrics",
    "reinit",
    "stop_fn",
    "use_dot_wandb",
    "x_files_dir",
    "x_sync_dir_suffix",
)
"""Python-only keys that are not fields on the settings proto."""

_DEEP_COPY_SETTINGS = (
    "azure_account_url_to_access_key",
    "config_paths",
    "capture_loggers",
    "fork_from",
    "ignore_globs",
    "resume_from",
    "x_extra_http_headers",
    "x_proxies",
    "x_stats_open_metrics_endpoints",
    "x_stats_open_metrics_filters",
    "x_stats_open_metrics_http_headers",
    "x_stats_disk_paths",
    "x_stats_gpu_device_ids",
)
"""Settings that must be deep-copied when cloning a Settings instance.

All of these must be safe to deep-copy, meaning they should essentially be
collections of primitive types. Settings of primitive types like 'str' should
not be in this list because they're immutable and thus safe to shallow-copy.
"""

_SHALLOW_COPY_SETTINGS = (
    "anonymous",
    "stop_fn",
    "backup_sync_dir_fn",
)
"""Settings that can be shallow-copied when cloning.

This is used for types that can't be deep-copied safely and aren't obviously
immutable. For example, `deepcopy(threading.Event().set)` raises an error,
so a Callable can't be deep-copied.
"""

_HISTORY_VALUE_ENCODING_FIELDS = (
    "x_history_value_encoding_typed",
    "x_history_value_encoding_json",
)
_ALLOW_PARTIAL_HISTORY_ENCODING = "_allow_partial_history_encoding"


class Settings(BaseModel, validate_assignment=True):
    """Settings for the W&B SDK.

    This class manages configuration settings for the W&B SDK,
    ensuring type safety and validation of all settings. Settings are accessible
    as attributes and can be initialized programmatically, through environment
    variables (`WANDB_ prefix`), and with configuration files.

    The settings are organized into three categories:
    1. Public settings: Core configuration options that users can safely modify to customize
       W&B's behavior for their specific needs.
    2. Internal settings: Settings prefixed with 'x_' that handle low-level SDK behavior.
       These settings are primarily for internal use and debugging. While they can be modified,
       they are not considered part of the public API and may change without notice in future
       versions.
    3. Computed settings: Read-only settings that are automatically derived from other settings or
       the environment.

    Settings are loaded from multiple sources. When the same setting is supplied
    by more than one source, the source listed later wins. From lowest to highest
    precedence:

    1. Default values defined on this `Settings` model.
    2. Configuration files (`~/.config/wandb/settings`, or the `settings` file in
       the directory named by the `WANDB_CONFIG_DIR` environment variable).
    3. Environment variables (those prefixed with `WANDB_`, e.g. `WANDB_MODE`).
    4. Values detected from the runtime environment, such as the hostname, the
       running program/script path, the Python executable, the Docker image, and
       Jupyter notebook details.
    5. SageMaker settings, when running in an Amazon SageMaker environment.
    6. The `settings` parameter of `wandb.setup()`.
    7. The `settings` parameter of `wandb.init()`.
    8. Certain `wandb.init()` parameters (for example, `mode=` overrides the
       `mode` setting).
    """

    # Pydantic Model configuration.
    model_config = ConfigDict(
        extra="forbid",  # throw an error if extra fields are provided
        validate_default=True,  # validate default values
        use_attribute_docstrings=True,  # for field descriptions
        revalidate_instances="always",
    )

    # Public settings.

    allow_media_symlink: bool = False
    """Whether to symlink media files to the run directory.

    If true, media files will be symlinked or hardlinked to the
    run directory instead of copied. This may result in faster
    logging and reduced disk usage. However, deleting or modifying
    the original files before upload to the W&B server will be
    reflected in the uploaded data.
    """

    allow_offline_artifacts: bool = True
    """Flag to allow table artifacts to be synced in offline mode.

    To revert to the old behavior, set this to False.
    """

    allow_val_change: bool = False
    """Flag to allow modification of `Config` values after they've been set."""

    anonymous: deprecation.DoNotSet = Field(
        default=deprecation.UNSET,
        exclude=True,
    )
    """Deprecated and will be removed."""

    api_key: str | None = None
    """The W&B API key."""

    azure_account_url_to_access_key: dict[str, str] | None = None
    """Mapping of Azure account URLs to their corresponding access keys for Azure integration."""

    app_url_override: str | None = None
    """Override for the 'app' URL for the W&B UI.

    The `app_url` is normally computed based on `base_url`, but this can be
    used to set it explicitly.

    WANDB_APP_URL is the corresponding environment variable.
    """

    base_url: str = urls.DEFAULT_BASE_URL
    """The URL of the W&B backend for data synchronization."""

    code_dir: str | None = None
    """Directory containing the code to be tracked by W&B."""

    config_paths: Sequence[str] | None = None
    """Paths to files to load configuration from into the `Config` object."""

    console: Literal["auto", "off", "wrap", "redirect", "wrap_raw", "wrap_emu"] = Field(
        default="auto",
        validate_default=True,
    )
    """The type of console capture to be applied.

    Possible values are:
    - "auto" - Automatically selects the console capture method based on the
      system environment and settings.
    - "off" - Disables console capture.
    - "redirect" - Redirects low-level file descriptors for capturing output.
    - "wrap" - Overrides the write methods of sys.stdout/sys.stderr. Will be
      mapped to either "wrap_raw" or "wrap_emu" based on the state of the system.
    - "wrap_raw" - Same as "wrap" but captures raw output directly instead of
      through an emulator. Derived from the `wrap` setting and should not be set manually.
    - "wrap_emu" - Same as "wrap" but captures output through an emulator.
      Derived from the `wrap` setting and should not be set manually.
    """

    console_multipart: bool = False
    """Enable multipart console logging.

    When True, the SDK writes console output to timestamped files
    under the `logs/` directory instead of a single `output.log`.

    Each part is uploaded as soon as it is closed, giving users live
    access to logs while the run is active. Rollover cadence is
    controlled by `console_chunk_max_bytes` and/or `console_chunk_max_seconds`.
    If both limits are `0`, all logs are uploaded once at run finish.

    Note: Uploaded chunks are immutable; terminal control sequences
    that modify previous lines (e.g., progress bars using carriage returns)
    only affect the current chunk.
    """

    console_chunk_max_bytes: int = 0
    """Size-based rollover threshold for multipart console logs, in bytes.

    Starts a new console log file when the current part reaches this
    size. Has an effect only when `console_multipart` is `True`.
    Can be combined with `console_chunk_max_seconds`; whichever limit is
    hit first triggers the rollover. A value of `0` disables the
    size-based limit.
    """

    console_chunk_max_seconds: int = 0
    """Time-based rollover threshold for multipart console logs, in seconds.

    Starts a new console log file after this many seconds have elapsed
    since the current part began. Requires `console_multipart` to be
    `True`.  May be used with `console_chunk_max_bytes`; the first limit
    reached closes the part. A value of `0` disables the time-based
    limit.
    """

    capture_loggers: dict[str, str] | None = None
    """Names of Python loggers to capture into the run's Logs tab.

    A mapping of logger name to minimum log level. When set, wandb installs a
    logging.Handler on each named logger and removes it when the run finishes.
    Log records emitted by those loggers are published as console output to the
    run, similar to stdout/stderr capture.

    Log records are formatted the same as `logging.basicConfig()`, like
    `INFO:my_module:Some message.` This is not currently customizable.

    To capture all logs, pass the name of the root logger, which is 'root'.

    This is independent of the `console` setting: both can be active
    simultaneously.

    Example:
    ```python
    wandb.init(
        settings=wandb.Settings(
            console="off",
            capture_loggers={
                "my_app": "INFO",
                "my_app.training": "ERROR",
            },
        ),
    )
    ```
    """

    credentials_file: str = Field(
        default_factory=lambda: _path_convert(
            "~", ".config", "wandb", "credentials.json"
        )
    )
    """Path to file for writing temporary access tokens."""

    disable_code: bool = False
    """Whether to disable capturing the code."""

    disable_git: bool = False
    """Whether to disable capturing the git state."""

    disable_git_fork_point: bool = True
    """Whether to disable inferring fork point from remote branches

    When set to True, the SDK will use the latest commit from the upstream
    branch, if one is set. Otherwise skip generating the diff patch.

    When set to False, the SDK will try to use the latest commit from the upstream branch,
    if one is set.
    Otherwise, it will find the closest commit from all remote branches.
    This may impact performance for repos with many upstream branches.
    """

    disable_job_creation: bool = True
    """Whether to disable the creation of a job artifact for W&B Launch."""

    docker: str | None = None
    """The Docker image used to execute the script."""

    email: str | None = None
    """The email address of the user."""

    entity: str | None = None
    """The W&B entity, such as a user or a team."""

    organization: str | None = None
    """The W&B organization."""

    force: bool = False
    """Whether to pass the `force` flag to `wandb.login()`."""

    fork_from: RunMoment | None = None
    """Specifies a point in a previous execution of a run to fork from.

    The point is defined by the run ID, a metric, and its value.
    Currently, only the metric '_step' is supported.
    """

    git_commit: str | None = None
    """The git commit hash to associate with the run."""

    git_remote: str = "origin"
    """The git remote to associate with the run."""

    git_remote_url: str | None = None
    """The URL of the git remote repository."""

    git_root: str | None = None
    """Root directory of the git repository."""

    heartbeat_seconds: int = 30
    """Interval in seconds between heartbeat signals sent to the W&B servers.

    <!-- lazydoc-ignore -->
    """

    host: str | None = None
    """Hostname of the machine running the script."""

    http_proxy: str | None = None
    """Custom proxy servers for http requests to W&B."""

    https_proxy: str | None = None
    """Custom proxy servers for https requests to W&B."""

    identity_token_file: str | None = None
    """Path to file containing an identity token (JWT) for authentication."""

    ignore_globs: Sequence[str] = ()
    """Unix glob patterns relative to `files_dir` specifying files to exclude from upload."""

    init_timeout: float = 90.0
    """Time in seconds to wait for the `wandb.init` call to complete before timing out."""

    finish_timeout: float = 0.0
    """Time in seconds to wait for data to upload at the end of a run.

    Setting this can limit costs caused by slow uploads to W&B at the end of a
    run, with the trade-off that the run will be marked crashed and may be
    missing some data. The default is for `run.finish()` to block until all
    data finishes uploading.

    If this is set to a number greater than zero, W&B gives up on uploading a
    run's data after this many seconds at the end of a run, unblocking your
    script. After some time, the run becomes Crashed or Failed in the UI. Any
    unuploaded data is still stored on disk and can be uploaded with `wandb
    sync`.

    Use the `finish_timeout_raises` setting to raise an error in addition to
    printing a warning message.

    Runs shut down by `wandb.teardown()` (which automatically runs at the end
    of a script in an atexit hook) will also respect this setting.
    """

    finish_timeout_raises: bool = False
    """Whether to raise a TimeoutError if finish_timeout expires.

    Using this together with the `finish_timeout` setting causes `run.finish()`
    to raise a TimeoutError after a timeout in addition to printing a message.

    Note that `run.finish()` is called implicitly when using a Run as a context
    manager:

        with wandb.init() as run:
            ...  # run.finish() executes at the end of the `with` block

    This does not cause `wandb.teardown()` to raise an error (since it runs
    at the end of a script anyway).
    """

    insecure_disable_ssl: bool = False
    """Whether to insecurely disable SSL verification."""

    job_name: str | None = None
    """Name of the Launch job running the script."""

    job_source: Literal["repo", "artifact", "image"] | None = None
    """Source type for Launch."""

    label_disable: bool = False
    """Whether to disable automatic labeling features."""

    launch: bool = False
    """Flag to indicate if the run is being launched through W&B Launch.

    <!-- lazydoc-ignore -->
    """

    launch_config_path: str | None = None
    """Path to the launch configuration file."""

    login_timeout: float | None = None
    """Time in seconds to wait for login operations before timing out."""

    mode: Literal["online", "offline", "shared", "disabled", "dryrun", "run"] = Field(
        default="online",
        validate_default=True,
    )
    """The operating mode for W&B logging and synchronization."""

    notebook_name: str | None = None
    """Name of the notebook if running in a Jupyter-like environment."""

    program: str | None = None
    """Path to the script that created the run, if available."""

    program_abspath: str | None = None
    """The absolute path from the root repository directory to the script that
    created the run.

    Root repository directory is defined as the directory containing the
    .git directory, if it exists. Otherwise, it's the current working directory.
    """

    program_relpath: str | None = None
    """The relative path to the script that created the run."""

    project: str | None = None
    """The W&B project ID."""

    quiet: bool = False
    """Flag to suppress non-essential output."""

    reinit: (
        Literal["default", "return_previous", "finish_previous", "create_new"] | bool
    ) = "default"
    """What to do when `wandb.init()` is called while a run is active.

    Options:
    - "default": Use "finish_previous" in notebooks and "return_previous"
        otherwise.
    - "return_previous": Return the most recently created run
        that is not yet finished. This does not update `wandb.run`; see
        the "create_new" option.
    - "finish_previous": Finish all active runs, then return a new run.
    - "create_new": Create a new run without modifying other active runs.
        Does not update `wandb.run` and top-level functions like `wandb.log`.
        Because of this, some older integrations that rely on the global run
        will not work.

    Can also be a boolean, but this is deprecated. False is the same as
    "return_previous", and True is the same as "finish_previous".
    """

    relogin: bool = False
    """Flag to force a new login attempt."""

    resume: Literal["allow", "must", "never", "auto"] | None = None
    """Specifies the resume behavior for the run.

    Options:
    - "must": Resumes from an existing run with the same ID. If no such run exists,
       it will result in failure.
    - "allow": Attempts to resume from an existing run with the same ID. If none is
       found, a new run will be created.
    - "never": Always starts a new run. If a run with the same ID already exists,
       it will result in failure.
    - "auto": Automatically resumes from the most recent failed run on the same
       machine.
    """

    resume_from: RunMoment | None = None
    """Specifies a point in a previous execution of a run to resume from.

    The point is defined by the run ID, a metric, and its value.
    Currently, only the metric '_step' is supported.
    """

    resumed: bool = False
    """Indication from the server about the state of the run.

    This is different from resume, a user provided flag.
    <!-- lazydoc-ignore -->
    """

    root_dir: str = Field(default_factory=lambda: os.path.abspath(os.getcwd()))
    """The root directory to use as the base for all run-related paths.

    In particular, this is used to derive the wandb directory and the run directory.
    """

    run_group: str | None = None
    """Group identifier for related runs.

    Used for grouping runs in the UI.
    """

    run_id: str | None = None
    """The ID of the run."""

    run_job_type: str | None = None
    """Type of job being run (e.g., training, evaluation)."""

    run_name: str | None = None
    """Human-readable name for the run."""

    run_notes: str | None = None
    """Additional notes or description for the run."""

    run_tags: tuple[str, ...] | None = None
    """Tags to associate with the run for organization and filtering."""

    sagemaker_disable: bool = False
    """Flag to disable SageMaker-specific functionality."""

    save_code: bool | None = None
    """Whether to save the code associated with the run."""

    settings_system: str | None = None
    """Path to the system-wide settings file."""

    stop_fn: Callable[[], None] | None = None
    """A callback to execute to stop the run.

    A run can be stopped through the web UI, or after a fatal error
    (if configured via a setting).

    By default, to stop a run, W&B sends a SIGINT to the main thread.
    Set this callback to override this behavior, like to use a different
    signal or to take some other action before interrupting.

    The callback runs in a separate thread. It runs soon after a stop is
    requested, but not immediately.
    """

    backup_sync_dir_fn: Callable[[pathlib.Path], None] | None = None
    """A callback used for backing up the run's sync directory.

    The callback runs in a separate thread during `run.finish()`, after the exit
    record is flushed.

    It receives the sync directory as a `pathlib.Path`.
    `run.finish()` waits for the callback to finish.
    """

    max_end_of_run_history_metrics: int = 10
    """Maximum number of history sparklines to display at the end of a run."""

    max_end_of_run_summary_metrics: int = 10
    """Maximum number of summary metrics to display at the end of a run."""

    show_colors: bool | None = None
    """Whether to use colored output in the console.

    <!-- lazydoc-ignore -->
    """

    show_emoji: bool | None = None
    """Whether to show emoji in the console output.

    <!-- lazydoc-ignore -->
    """

    show_errors: bool = True
    """Whether to display error messages."""

    show_info: bool = True
    """Whether to display informational messages."""

    show_warnings: bool = True
    """Whether to display warning messages."""

    silent: bool = False
    """Flag to suppress all output."""

    stop_on_fatal_error: bool = False
    """Whether to stop the run after a fatal error.

    After W&B hits an unrecoverable error while uploading data, it prints
    a message and stops uploading, but still allows logging more data.
    This is usually desirable: your training metrics get stored on disk
    and can be recovered using `wandb sync`, even if they aren't uploaded.

    This is not useful if your files get deleted after training.
    In that case, setting this to True will stop the run after a fatal error,
    as if the stop button was pressed in the web UI.
    """

    strict: bool | None = None
    """Whether to enable strict mode for validation and error checking."""

    summary_timeout: int = 60
    """Time in seconds to wait for summary operations before timing out."""

    summary_warnings: int = 5
    """Maximum number of summary warnings to display.

    <!-- lazydoc-ignore -->
    """

    sweep_id: str | None = None
    """Identifier of the sweep this run belongs to."""

    sweep_param_path: str | None = None
    """Path to the sweep parameters configuration."""

    symlink: bool = Field(default_factory=lambda: platform.system() != "Windows")
    """Whether to use symlinks (True by default except on Windows)."""

    sync_tensorboard: bool | None = None
    """Whether to synchronize TensorBoard logs with W&B."""

    table_raise_on_max_row_limit_exceeded: bool = False
    """Whether to raise an exception when table row limits are exceeded."""

    use_dot_wandb: bool | None = None
    """Whether to use a hidden `.wandb` or visible `wandb` directory for run data.

    If True, the SDK uses `.wandb`. If False, `wandb`.
    If not set, defaults to `.wandb` if it already exists, otherwise `wandb`.
    """

    username: str | None = None
    """Username."""

    # Internal settings.
    #
    # These are typically not meant to be set by the user and should not be considered
    # a part of the public API as they may change or be removed in future versions.

    x_cli_only_mode: bool = False
    """Flag to indicate that the SDK is running in CLI-only mode.

    <!-- lazydoc-ignore -->
    """

    x_disable_meta: bool = False
    """Flag to disable the collection of system metadata."""

    x_disable_stats: bool = False
    """Flag to disable the collection of system metrics."""

    x_disable_viewer: bool = False
    """Flag to disable the early viewer query.

    <!-- lazydoc-ignore -->
    """

    x_disable_machine_info: bool = False
    """Flag to disable automatic machine info collection.

    <!-- lazydoc-ignore -->
    """

    x_executable: str | None = None
    """Path to the Python executable.

    <!-- lazydoc-ignore -->
    """

    x_extra_http_headers: dict[str, str] | None = None
    """Additional headers to add to all outgoing HTTP requests."""

    x_application: str = ""
    """The W&B-provided application or feature being used.

    If not set, then `wandb sync` uses the default value "wandb-sync", and
    `wandb.init()` in Python uses the default value "wandb-init".

    SDKs or applications that wrap the W&B SDK can provide a different value
    for telemetry purposes.

    This is set as the X-Wandb-Application request header where appropriate.

    <!-- lazydoc-ignore -->
    """

    x_file_stream_max_bytes: int | None = None
    """An approximate maximum request size for the filestream API.

    Its purpose is to prevent HTTP requests from failing due to
    containing too much data. This number is approximate:
    requests will be slightly larger.
    <!-- lazydoc-ignore -->
    """

    x_file_stream_max_line_bytes: int | None = None
    """Maximum line length for filestream JSONL files.

    <!-- lazydoc-ignore -->
    """

    x_file_stream_transmit_interval: float | None = None
    """Interval in seconds between filestream transmissions.

    <!-- lazydoc-ignore -->
    """

    x_file_stream_no_gzip: bool = True
    """Whether to disable gzip compression of filestream request bodies.

    <!-- lazydoc-ignore -->
    """

    # Filestream retry client configuration.

    x_file_stream_retry_max: int | None = None
    """Max number of retries for filestream operations.

    <!-- lazydoc-ignore -->
    """

    x_file_stream_retry_wait_min_seconds: float | None = None
    """Minimum wait time between retries for filestream operations.

    <!-- lazydoc-ignore -->
    """

    x_file_stream_retry_wait_max_seconds: float | None = None
    """Maximum wait time between retries for filestream operations.

    <!-- lazydoc-ignore -->
    """

    x_file_stream_timeout_seconds: float | None = None
    """Timeout in seconds for individual filestream HTTP requests.

    <!-- lazydoc-ignore -->
    """

    # file transfer retry client configuration

    x_file_transfer_retry_max: int | None = None
    """Max number of retries for file transfer operations.

    <!-- lazydoc-ignore -->
    """

    x_file_transfer_retry_wait_min_seconds: float | None = None
    """Minimum wait time between retries for file transfer operations.

    <!-- lazydoc-ignore -->
    """

    x_file_transfer_retry_wait_max_seconds: float | None = None
    """Maximum wait time between retries for file transfer operations.

    <!-- lazydoc-ignore -->
    """

    x_file_transfer_timeout_seconds: float | None = None
    """Timeout in seconds for individual file transfer HTTP requests.

    <!-- lazydoc-ignore -->
    """

    x_files_dir: str | None = None
    """Override setting for the computed files_dir.

    DEPRECATED, DO NOT USE. This private setting is not respected by wandb-core
    but will continue to work for some legacy Python code.

    <!-- lazydoc-ignore -->
    """

    x_flow_control_custom: bool | None = None
    """Flag indicating custom flow control for filestream.

    TODO: Not implemented in wandb-core.
    <!-- lazydoc-ignore -->
    """

    x_flow_control_disabled: bool | None = None
    """Flag indicating flow control is disabled for filestream.

    TODO: Not implemented in wandb-core.
    <!-- lazydoc-ignore -->
    """

    # graphql retry client configuration

    x_graphql_retry_max: int | None = None
    """Max number of retries for GraphQL operations.

    <!-- lazydoc-ignore -->
    """

    x_graphql_retry_wait_min_seconds: float | None = None
    """Minimum wait time between retries for GraphQL operations.

    <!-- lazydoc-ignore -->
    """

    x_graphql_retry_wait_max_seconds: float | None = None
    """Maximum wait time between retries for GraphQL operations.

    <!-- lazydoc-ignore -->
    """

    x_graphql_timeout_seconds: float | None = None
    """Timeout in seconds for individual GraphQL requests.

    <!-- lazydoc-ignore -->
    """

    x_history_value_encoding_typed: bool = False
    """Whether history records include typed values.

    <!-- lazydoc-ignore -->
    """

    x_history_value_encoding_json: bool = True
    """Whether history records include JSON values. At least one encoding must be enabled.

    <!-- lazydoc-ignore -->
    """

    x_internal_check_process: float = 8.0
    """Interval for internal process health checks in seconds.

    <!-- lazydoc-ignore -->
    """

    x_jupyter_name: str | None = None
    """Name of the Jupyter notebook.

    <!-- lazydoc-ignore -->
    """

    x_jupyter_path: str | None = None
    """Path to the Jupyter notebook.

    <!-- lazydoc-ignore -->
    """

    x_jupyter_root: str | None = None
    """Root directory of the Jupyter notebook.

    <!-- lazydoc-ignore -->
    """

    x_label: str | None = None
    """Label to assign to system metrics and console logs collected for the run.

    This is used to group data by on the frontend and can be used to distinguish data
    from different processes in a distributed training job.
    """

    x_live_policy_rate_limit: int | None = None
    """Rate limit for live policy updates in seconds.

    <!-- lazydoc-ignore -->
    """

    x_live_policy_wait_time: int | None = None
    """Wait time between live policy updates in seconds.

    <!-- lazydoc-ignore -->
    """

    x_log_level: int = logging.INFO
    """Logging level for internal operations.

    <!-- lazydoc-ignore -->
    """

    x_network_buffer: int | None = None
    """Size of the network buffer used in flow control.

    TODO: Not implemented in wandb-core.
    <!-- lazydoc-ignore -->
    """

    x_primary: bool = Field(
        default=True, validation_alias=AliasChoices("x_primary", "x_primary_node")
    )
    """Determines whether to save internal wandb files and metadata.

    In a distributed setting, this is useful for avoiding file overwrites
    from secondary processes when only system metrics and logs are needed,
    as the primary process handles the main logging.
    """

    x_proxies: dict[str, str] | None = None
    """Custom proxy servers for requests to W&B.

    This is deprecated and will be removed in a future release.
    Please use `http_proxy` and `https_proxy` instead.
    <!-- lazydoc-ignore -->
    """

    x_runqueue_item_id: str | None = None
    """ID of the Launch run queue item being processed.

    <!-- lazydoc-ignore -->
    """

    x_save_requirements: bool = True
    """Flag to save the requirements file."""

    x_service_transport: str | None = None
    """Transport method for communication with the wandb service.

    <!-- lazydoc-ignore -->
    """

    x_service_wait: float = 30.0
    """Time in seconds to wait for the wandb-core internal service to start."""

    x_skip_transaction_log: bool = False
    """Whether to skip saving the run events to the transaction log.

    This is only relevant for online runs. Can be used to reduce the amount of
    data written to disk.

    Should be used with caution, as it removes the gurantees about
    recoverability.
    """

    x_start_time: float | None = None
    """The start time of the run in seconds since the Unix epoch.

    <!-- lazydoc-ignore -->
    """

    x_stats_pid: int = os.getpid()
    """PID of the process that started the wandb-core process to collect system stats for.

    <!-- lazydoc-ignore -->
    """

    x_stats_sampling_interval: float = Field(default=15.0)
    """Sampling interval for the system monitor in seconds."""

    x_stats_neuron_monitor_config_path: str | None = None
    """Path to the default config file for the neuron-monitor tool.

    This is used to monitor AWS Trainium devices.
    <!-- lazydoc-ignore -->
    """

    x_stats_dcgm_exporter: str | None = None
    """Endpoint to extract Nvidia DCGM metrics from.

    Options:
     - Extract DCGM-related metrics from a query to the Prometheus `/api/v1/query` endpoint.
        It is a common practice to aggregate metrics reported by the instances of the DCGM Exporter
        running on different nodes in a cluster using Prometheus.
     - TODO: Parse metrics directly from the `/metrics` endpoint of the DCGM Exporter.

    Examples:
     - `http://localhost:9400/api/v1/query?query=DCGM_FI_DEV_GPU_TEMP{node="l1337", cluster="globular"}`.
     - TODO: `http://192.168.0.1:9400/metrics`.
    <!-- lazydoc-ignore -->
    """

    x_stats_open_metrics_endpoints: dict[str, str] | None = None
    """OpenMetrics `/metrics` endpoints to monitor for system metrics."""

    x_stats_open_metrics_filters: dict[str, dict[str, str]] | Sequence[str] | None = (
        None
    )
    """Filter to apply to metrics collected from OpenMetrics `/metrics` endpoints.

    Supports two formats:
     - `{"metric regex pattern, including endpoint name as prefix": {"label": "label value regex pattern"}}`
     - `("metric regex pattern 1", "metric regex pattern 2", ...)`
    """

    x_stats_open_metrics_http_headers: dict[str, str] | None = None
    """HTTP headers to add to OpenMetrics requests."""

    x_stats_disk_paths: Sequence[str] | None = ("/",)
    """System paths to monitor for disk usage."""

    x_stats_cpu_count: int | None = None
    """System CPU count.

    If set, overrides the auto-detected value in the run metadata.
    """

    x_stats_cpu_logical_count: int | None = None
    """Logical CPU count.

    If set, overrides the auto-detected value in the run metadata.
    """

    x_stats_gpu_count: int | None = None
    """GPU device count.

    If set, overrides the auto-detected value in the run metadata.
    """

    x_stats_gpu_type: str | None = None
    """GPU device type.

    If set, overrides the auto-detected value in the run metadata.
    """

    x_stats_gpu_device_ids: Sequence[int] | None = None
    """GPU device indices to monitor.

    If not set, the system monitor captures metrics for all GPUs.
    Assumes 0-based indexing matching CUDA/ROCm device enumeration.
    """

    x_stats_buffer_size: int = 0
    """Number of system metric samples to buffer in memory in the wandb-core process.

    Can be accessed via run._system_metrics.
    <!-- lazydoc-ignore -->
    """

    x_stats_coreweave_metadata_base_url: str = "http://169.254.169.254"
    """The scheme and hostname for contacting the CoreWeave metadata server.

    Only accessible from within a CoreWeave cluster.
    <!-- lazydoc-ignore -->
    """

    x_stats_coreweave_metadata_endpoint: str = "/api/v2/cloud-init/meta-data"
    """The relative path on the CoreWeave metadata server to which to make requests.

    This must not include the schema and hostname prefix.
    Only accessible from within a CoreWeave cluster.
    <!-- lazydoc-ignore -->
    """

    x_stats_track_process_tree: bool = False
    """Monitor the entire process tree for resource usage, starting from `x_stats_pid`.

    When `True`, the system monitor aggregates the RSS, CPU%, and thread count
    from the process with PID `x_stats_pid` and all of its descendants.
    This can have a performance overhead and is disabled by default.
    """

    x_stats_no_cgroup: bool = False
    """Disable cgroup v2 CPU and memory limits for system metric percentages."""

    x_stats_self_usage: bool = "dev" in wandb.__version__ or "rc" in wandb.__version__
    """Report the CPU and memory used by W&B's own processes.

    Adds the `wandb.cpu` and `wandb.memory.rssMB` system metrics. On by default
    in development and release-candidate versions, off in releases.
    """

    x_stats_typed: bool = False
    """Store the typed form of each system metrics sample in the transaction log.

    The typed sample is stored next to the legacy items, which are always
    written.
    """

    x_sync: bool = False
    """Flag to indicate whether we are syncing a run from the transaction log.

    <!-- lazydoc-ignore -->
    """

    x_sync_dir_suffix: str = ""
    """Suffix to add to the run's directory name (sync_dir).

    This is set in wandb.init() to avoid naming conflicts.
    If set, it is joined to the default name with a dash.
    """

    x_transaction_log_flush_interval: float = 15.0
    """Interval in seconds between flushes of run data to the run's `.wandb` file.

    Tools that read the file, such as `wandb leet`, see a running run's
    progress after each flush. Set to 0 to write data only when a buffer
    fills or the run finishes.

    <!-- lazydoc-ignore -->
    """

    x_update_finish_state: bool = True
    """Flag to indicate whether this process can update the run's final state on the server.

    Set to False in distributed training when only the main process should determine the final state.
    """

    # Model validator to catch legacy settings.
    @model_validator(mode="before")
    @classmethod
    def catch_private_settings(cls, values):
        """Check if a private field is provided and assign to the corresponding public one.

        This is a compatibility layer to handle previous versions of the settings.

        <!-- lazydoc-ignore -->
        """
        new_values = {}
        for key in values:
            # Internal settings are prefixed with "x_" instead of "_"
            # as Pydantic does not allow "_" in field names.
            if key.startswith("_"):
                new_values["x" + key] = values[key]
            else:
                new_values[key] = values[key]
        return new_values

    @model_validator(mode="after")
    def validate_mutual_exclusion_of_branching_args(self) -> Self:
        """Check if `fork_from`, `resume`, and `resume_from` are mutually exclusive.

        <!-- lazydoc-ignore -->
        """
        if (
            sum(o is not None for o in [self.fork_from, self.resume, self.resume_from])
            > 1
        ):
            raise ValueError(
                "`fork_from`, `resume`, or `resume_from` are mutually exclusive. "
                "Please specify only one of them."
            )
        return self

    @model_validator(mode="after")
    def validate_skip_transaction_log(self):
        """Validate x_skip_transaction_log.

        <!-- lazydoc-ignore -->
        """
        if self._offline and self.x_skip_transaction_log:
            raise ValueError("Cannot skip transaction log in offline mode")
        return self

    # Field validators.
    @field_validator("anonymous", mode="after")
    @classmethod
    def validate_anonymous(cls, value: object) -> object:
        if value is not deprecation.UNSET:
            wandb.termwarn(
                "The anonymous setting has no effect and will be removed"
                + " in a future version.",
                repeat=False,
            )

        return value

    @field_validator("api_key", mode="after")
    @classmethod
    def validate_api_key(cls, value):
        """Validate the API key.

        <!-- lazydoc-ignore -->
        """
        if value is not None and (len(value) > len(value.strip())):
            raise UsageError("API key cannot start or end with whitespace")
        return value

    @field_validator("base_url", mode="after")
    @classmethod
    def validate_base_url(cls, value):
        """Validate the base URL.

        <!-- lazydoc-ignore -->
        """
        urls.validate_url(value)
        value = urls.normalize_forge_base_url(value)
        # wandb.ai-specific checks
        if re.match(r".*wandb\.ai[^\.]*$", value) and "api." not in value:
            # user might guess app.wandb.ai or wandb.ai is the default cloud server
            raise ValueError(
                f"{value} is not a valid server address,"
                f" did you mean {urls.DEFAULT_BASE_URL}?"
            )
        elif re.match(r".*wandb\.ai[^\.]*$", value) and not value.startswith("https"):
            raise ValueError(f"http is not secure, please use {urls.DEFAULT_BASE_URL}")
        return value.rstrip("/")

    @field_validator("code_dir", mode="before")
    @classmethod
    def validate_code_dir(cls, value):
        """Validate the code directory.

        <!-- lazydoc-ignore -->
        """
        # TODO: add native support for pathlib.Path
        if isinstance(value, pathlib.Path):
            return str(value)
        return value

    @field_validator("console", mode="after")
    @classmethod
    def validate_console(cls, value, values):
        """Validate the console capture method.

        <!-- lazydoc-ignore -->
        """
        if value != "auto":
            return value

        return "wrap"

    @field_validator("console_chunk_max_bytes", mode="after")
    @classmethod
    def validate_console_chunk_max_bytes(cls, value):
        """Validate the console_chunk_max_bytes value.

        <!-- lazydoc-ignore -->
        """
        if value < 0:
            raise ValueError("console_chunk_max_bytes must be non-negative")

        return value

    @field_validator("console_chunk_max_seconds", mode="after")
    @classmethod
    def validate_console_chunk_max_seconds(cls, value):
        """Validate the console_chunk_max_seconds value.

        <!-- lazydoc-ignore -->
        """
        if value < 0:
            raise ValueError("console_chunk_max_seconds must be non-negative")

        return value

    @field_validator("x_executable", mode="before")
    @classmethod
    def validate_x_executable(cls, value):
        """Validate the Python executable path.

        <!-- lazydoc-ignore -->
        """
        # TODO: add native support for pathlib.Path
        if isinstance(value, pathlib.Path):
            return str(value)
        return value

    @field_validator("x_extra_http_headers", mode="before")
    @classmethod
    def validate_x_extra_http_headers(cls, value):
        if isinstance(value, str):
            return json.loads(value)
        return value

    @field_validator("x_file_stream_max_line_bytes", mode="after")
    @classmethod
    def validate_file_stream_max_line_bytes(cls, value):
        """Validate the maximum line length for filestream JSONL files.

        <!-- lazydoc-ignore -->
        """
        if value is not None and value < 1:
            raise ValueError("File stream max line bytes must be greater than 0")
        return value

    @field_validator("x_files_dir", mode="before")
    @classmethod
    def validate_x_files_dir(cls, value):
        """Validate the files directory.

        <!-- lazydoc-ignore -->
        """
        # TODO: add native support for pathlib.Path
        if isinstance(value, pathlib.Path):
            return str(value)
        return value

    @field_validator("fork_from", mode="before")
    @classmethod
    def validate_fork_from(cls, value, values) -> RunMoment | None:
        """Validate the fork_from field.

        <!-- lazydoc-ignore -->
        """
        run_moment = cls._runmoment_preprocessor(value)

        values = values.data

        if (
            run_moment
            and values.get("run_id") is not None
            and values.get("run_id") == run_moment.run
        ):
            raise ValueError(
                "Provided `run_id` is the same as the run to `fork_from`. "
                "Please provide a different `run_id` or remove the `run_id` argument. "
                "If you want to rewind the current run, please use `resume_from` instead."
            )
        return run_moment

    @model_validator(mode="wrap")
    @classmethod
    def validate_history_value_encodings(
        cls,
        values: Any,
        handler: ModelWrapValidatorHandler[Self],
        info: ValidationInfo,
    ) -> Self:
        # Model validation can fail after assignment changes the instance.
        previous = values.__dict__.copy() if isinstance(values, cls) else None
        previous_fields = (
            values.model_fields_set.copy() if previous is not None else None
        )
        valid_encoding = False
        try:
            result = handler(values)
            valid_encoding = (
                bool(info.context and info.context.get(_ALLOW_PARTIAL_HISTORY_ENCODING))
                or result.x_history_value_encoding_json
                or result.x_history_value_encoding_typed
            )
        finally:
            if not valid_encoding and previous is not None:
                values.__dict__.clear()
                values.__dict__.update(previous)
                object.__setattr__(values, "__pydantic_fields_set__", previous_fields)
        if not valid_encoding:
            raise ValueError("at least one history value encoding must be enabled")
        return result

    @field_validator("http_proxy", mode="after")
    @classmethod
    def validate_http_proxy(cls, value):
        """Validate the HTTP proxy.

        <!-- lazydoc-ignore -->
        """
        if value is None:
            return None
        urls.validate_url(value)
        return value.rstrip("/")

    @field_validator("https_proxy", mode="after")
    @classmethod
    def validate_https_proxy(cls, value):
        """Validate the HTTPS proxy.

        <!-- lazydoc-ignore -->
        """
        if value is None:
            return None
        urls.validate_url(value)
        return value.rstrip("/")

    @field_validator("ignore_globs", mode="after")
    @classmethod
    def validate_ignore_globs(cls, value):
        """Validate the ignore globs.

        <!-- lazydoc-ignore -->
        """
        return tuple(value) if not isinstance(value, tuple) else value

    @field_validator("program", mode="before")
    @classmethod
    def validate_program(cls, value):
        """Validate the program path.

        <!-- lazydoc-ignore -->
        """
        # TODO: add native support for pathlib.Path
        if isinstance(value, pathlib.Path):
            return str(value)
        return value

    @field_validator("program_abspath", mode="before")
    @classmethod
    def validate_program_abspath(cls, value):
        """Validate the absolute program path.

        <!-- lazydoc-ignore -->
        """
        # TODO: add native support for pathlib.Path
        if isinstance(value, pathlib.Path):
            return str(value)
        return value

    @field_validator("program_relpath", mode="before")
    @classmethod
    def validate_program_relpath(cls, value):
        """Validate the relative program path.

        <!-- lazydoc-ignore -->
        """
        # TODO: add native support for pathlib.Path
        if isinstance(value, pathlib.Path):
            return str(value)
        return value

    @field_validator("project", mode="after")
    @classmethod
    def validate_project(cls, value, values):
        """Validate the project name.

        <!-- lazydoc-ignore -->
        """
        if value is None:
            return None
        invalid_chars_list = list("/\\#?%:")
        if len(value) > 128:
            raise UsageError(f"Invalid project name {value!r}: exceeded 128 characters")
        invalid_chars = {char for char in invalid_chars_list if char in value}
        if invalid_chars:
            raise UsageError(
                f"Invalid project name {value!r}: "
                f"cannot contain characters {','.join(invalid_chars_list)!r}, "
                f"found {','.join(invalid_chars)!r}"
            )
        return value

    @field_validator("resume", mode="before")
    @classmethod
    def validate_resume(cls, value):
        """Validate the resume behavior.

        <!-- lazydoc-ignore -->
        """
        if value is False:
            return None
        if value is True:
            return "auto"
        return value

    @field_validator("resume_from", mode="before")
    @classmethod
    def validate_resume_from(cls, value, values) -> RunMoment | None:
        """Validate the resume_from field.

        <!-- lazydoc-ignore -->
        """
        run_moment = cls._runmoment_preprocessor(value)

        values = values.data

        if (
            run_moment
            and values.get("run_id") is not None
            and values.get("run_id") != run_moment.run
        ):
            raise ValueError(
                "Both `run_id` and `resume_from` have been specified with different ids."
            )
        return run_moment

    @field_validator("root_dir", mode="before")
    @classmethod
    def validate_root_dir(cls, value):
        """Validate the root directory.

        <!-- lazydoc-ignore -->
        """
        # TODO: add native support for pathlib.Path
        if isinstance(value, pathlib.Path):
            return str(value)
        return value

    @field_validator("run_id", mode="after")
    @classmethod
    def validate_run_id(cls, value, values):
        """Validate the run ID.

        <!-- lazydoc-ignore -->
        """
        if value is None:
            return None

        if len(value) == 0:
            raise UsageError("Run ID cannot be empty")
        if len(value) > len(value.strip()):
            raise UsageError("Run ID cannot start or end with whitespace")
        if not bool(value.strip()):
            raise UsageError("Run ID cannot contain only whitespace")

        # check if the run id contains any reserved characters
        reserved_chars = ":;,#?/'"
        if any(char in reserved_chars for char in value):
            raise UsageError(f"Run ID cannot contain the characters: {reserved_chars}")
        return value

    @field_validator("settings_system", mode="after")
    @classmethod
    def validate_settings_system(cls, value):
        """Validate the system settings file path.

        <!-- lazydoc-ignore -->
        """
        if value is None:
            return None
        elif isinstance(value, pathlib.Path):
            return str(_path_convert(value))
        else:
            return _path_convert(value)

    @field_validator("x_service_wait", mode="after")
    @classmethod
    def validate_service_wait(cls, value):
        """Validate the service wait time.

        <!-- lazydoc-ignore -->
        """
        if value < 0:
            raise UsageError("Service wait time cannot be negative")
        return value

    @field_validator("x_stats_coreweave_metadata_base_url", mode="after")
    @classmethod
    def validate_x_stats_coreweave_metadata_base_url(cls, value):
        urls.validate_url(value)
        return value.rstrip("/")

    @field_validator("x_stats_gpu_device_ids", mode="before")
    @classmethod
    def validate_x_stats_gpu_device_ids(cls, value):
        """Validate the GPU device IDs.

        <!-- lazydoc-ignore -->
        """
        if isinstance(value, str):
            return json.loads(value)
        return value

    @field_validator("x_stats_neuron_monitor_config_path", mode="before")
    @classmethod
    def validate_x_stats_neuron_monitor_config_path(cls, value):
        """Validate the path to the neuron-monitor config file.

        <!-- lazydoc-ignore -->
        """
        # TODO: add native support for pathlib.Path
        if isinstance(value, pathlib.Path):
            return str(value)
        return value

    @field_validator("x_stats_open_metrics_endpoints", mode="before")
    @classmethod
    def validate_stats_open_metrics_endpoints(cls, value):
        """Validate the OpenMetrics endpoints.

        <!-- lazydoc-ignore -->
        """
        if isinstance(value, str):
            return json.loads(value)
        return value

    @field_validator("x_stats_open_metrics_filters", mode="before")
    @classmethod
    def validate_stats_open_metrics_filters(cls, value):
        """Validate the OpenMetrics filters.

        <!-- lazydoc-ignore -->
        """
        if isinstance(value, str):
            return json.loads(value)
        return value

    @field_validator("x_stats_open_metrics_http_headers", mode="before")
    @classmethod
    def validate_stats_open_metrics_http_headers(cls, value):
        """Validate the OpenMetrics HTTP headers.

        <!-- lazydoc-ignore -->
        """
        if isinstance(value, str):
            return json.loads(value)
        return value

    @field_validator("x_stats_sampling_interval", mode="after")
    @classmethod
    def validate_stats_sampling_interval(cls, value):
        """Validate the stats sampling interval.

        <!-- lazydoc-ignore -->
        """
        if value < 0.1:
            raise UsageError("Stats sampling interval cannot be less than 0.1 seconds")
        return value

    @field_validator("sweep_id", mode="after")
    @classmethod
    def validate_sweep_id(cls, value):
        """Validate the sweep ID.

        <!-- lazydoc-ignore -->
        """
        if value is None:
            return None
        if len(value) == 0:
            raise UsageError("Sweep ID cannot be empty")
        if len(value) > len(value.strip()):
            raise UsageError("Sweep ID cannot start or end with whitespace")
        if not bool(value.strip()):
            raise UsageError("Sweep ID cannot contain only whitespace")
        return value

    @field_validator("run_tags", mode="before")
    @classmethod
    def validate_run_tags(cls, value):
        """Validate run tags.

        Validates that each tag:
        - Is between 1 and 64 characters in length (inclusive)
        - Converts single string values to tuple format
        - Preserves None values

        <!-- lazydoc-ignore -->

        Args:
            value: A string, list, tuple, or None representing tags

        Returns:
            tuple: A tuple of validated tags, or None

        Raises:
            ValueError: If any tag is empty or exceeds 64 characters
        """
        if value is None:
            return None

        # Convert to tuple if needed
        if isinstance(value, str):
            tags = (value,)
        else:
            tags = tuple(value)

        # Validate each tag and accumulate errors
        errors = []
        for i, tag in enumerate(tags):
            tag_str = str(tag)
            if len(tag_str) == 0:
                errors.append(
                    f"Tag at index {i} is empty. Tags must be between 1 and 64 characters"
                )
            elif len(tag_str) > 64:
                # Truncate long tags for display
                display_tag = (
                    f"{tag_str[:20]}...{tag_str[-20:]}"
                    if len(tag_str) > 43
                    else tag_str
                )
                errors.append(
                    f"Tag '{display_tag}' is {len(tag_str)} characters. Tags must be between 1 and 64 characters"
                )

        # Raise combined error if any validation issues were found
        if errors:
            raise ValueError("; ".join(errors))

        return tags

    @field_validator("sweep_param_path", mode="before")
    @classmethod
    def validate_sweep_param_path(cls, value):
        """Validate the sweep parameter path.

        <!-- lazydoc-ignore -->
        """
        # TODO: add native support for pathlib.Path
        if isinstance(value, pathlib.Path):
            return str(value)
        return value

    # Computed fields.

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _args(self) -> list[str]:
        if not self._jupyter:
            return sys.argv[1:]
        return []

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _aws_lambda(self) -> bool:
        """Check if we are running in a lambda environment."""
        return "AWS_LAMBDA_FUNCTION_NAME" in os.environ

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _code_path_local(self) -> str | None:
        """The relative path from the current working directory to the code path.

        For example, if the code path is /home/user/project/example.py, and the
        current working directory is /home/user/project, then the code path local
        is example.py.

        If couldn't find the relative path, this will be an empty string.
        """
        return self._get_program_relpath(self.program) if self.program else None

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _colab(self) -> bool:
        return "google.colab" in sys.modules

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _ipython(self) -> bool:
        return ipython.in_ipython()

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _jupyter(self) -> bool:
        return ipython.in_jupyter()

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _kaggle(self) -> bool:
        return util._is_likely_kaggle()

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _noop(self) -> bool:
        return self.mode == "disabled"

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _notebook(self) -> bool:
        return self._ipython or self._jupyter or self._colab or self._kaggle

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _offline(self) -> bool:
        return self.mode in ("offline", "dryrun")

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _os(self) -> str:
        """The operating system of the machine running the script."""
        return platform.platform(aliased=True)

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _platform(self) -> str:
        return f"{platform.system()}-{platform.machine()}".lower()

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _python(self) -> str:
        return f"{platform.python_implementation()} {platform.python_version()}"

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _shared(self) -> bool:
        """Whether we are in shared mode.

        In "shared" mode, multiple processes can write to the same run,
        for example from different machines.
        """
        return self.mode == "shared"

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _start_datetime(self) -> str:
        if self.x_start_time is None:
            return ""
        datetime_now = datetime.fromtimestamp(self.x_start_time)
        return datetime_now.strftime("%Y%m%d_%H%M%S")

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _tmp_code_dir(self) -> str:
        return _path_convert(self.sync_dir, "tmp", "code")

    @computed_field  # type: ignore[prop-decorator]
    @property
    def _windows(self) -> bool:
        return platform.system() == "Windows"

    @computed_field  # type: ignore[prop-decorator]
    @property
    def app_url(self) -> str:
        """The URL for the W&B UI, usually https://forge.coreweave.com/wandb.

        This is different from `base_url` (like https://api.forge.coreweave.com)
        which is used to access W&B APIs programmatically.
        """
        return self.app_url_override or util.api_to_app_url(self.base_url)

    @computed_field  # type: ignore[prop-decorator]
    @property
    def colab_url(self) -> str | None:
        """The URL to the Colab notebook, if running in Colab."""
        if not self._colab:
            return None
        if self.x_jupyter_path and self.x_jupyter_path.startswith("fileId="):
            unescaped = unquote(self.x_jupyter_path)
            return "https://colab.research.google.com/notebook#" + unescaped
        return None

    @computed_field  # type: ignore[prop-decorator]
    @property
    def deployment(self) -> Literal["local", "cloud"]:
        return "local" if self.is_local else "cloud"

    @computed_field  # type: ignore[prop-decorator]
    @property
    def files_dir(self) -> str:
        """Absolute path to the local directory where the run's files are stored."""
        # Must match the logic in settings.go in the service process.
        return self.x_files_dir or _path_convert(self.sync_dir, "files")

    @computed_field  # type: ignore[prop-decorator]
    @property
    def is_local(self) -> bool:
        return not urls.is_forge_host(self.base_url)

    @computed_field  # type: ignore[prop-decorator]
    @property
    def log_dir(self) -> str:
        """The directory for storing log files."""
        return _path_convert(self.sync_dir, "logs")

    @computed_field  # type: ignore[prop-decorator]
    @property
    def log_internal(self) -> str:
        """The path to the file to use for internal logs."""
        return _path_convert(self.log_dir, "debug-internal.log")

    @computed_field  # type: ignore[prop-decorator]
    @property
    def log_symlink_internal(self) -> str:
        """The path to the symlink to the internal log file of the most recent run."""
        return _path_convert(self.wandb_dir, "debug-internal.log")

    @computed_field  # type: ignore[prop-decorator]
    @property
    def log_symlink_user(self) -> str:
        """The path to the symlink to the user-process log file of the most recent run."""
        return _path_convert(self.wandb_dir, "debug.log")

    @computed_field  # type: ignore[prop-decorator]
    @property
    def log_user(self) -> str:
        """The path to the file to use for user-process logs."""
        return _path_convert(self.log_dir, "debug.log")

    @computed_field  # type: ignore[prop-decorator]
    @property
    def project_url(self) -> str:
        """The W&B URL where the project can be viewed."""
        project_url = self._project_url_base()
        if not project_url:
            return ""

        return project_url

    @computed_field  # type: ignore[prop-decorator]
    @property
    def resume_fname(self) -> str:
        """The path to the resume file."""
        return _path_convert(self.wandb_dir, "wandb-resume.json")

    @computed_field  # type: ignore[prop-decorator]
    @property
    def run_mode(self) -> Literal["run", "offline-run"]:
        """The mode of the run. Can be either "run" or "offline-run"."""
        return "run" if not self._offline else "offline-run"

    @computed_field  # type: ignore[prop-decorator]
    @property
    def run_url(self) -> str:
        """The W&B URL where the run can be viewed."""
        project_url = self._project_url_base()
        if not all([project_url, self.run_id]):
            return ""

        # Exclude specific safe characters from URL encoding to prevent 404 errors
        safe_chars = "=+&$@"
        return f"{project_url}/runs/{quote(self.run_id or '', safe=safe_chars)}"

    @computed_field  # type: ignore[prop-decorator]
    @property
    def settings_workspace(self) -> str:
        """The path to the workspace settings file."""
        return _path_convert(self.wandb_dir, "settings")

    @computed_field  # type: ignore[prop-decorator]
    @property
    def sweep_url(self) -> str:
        """The W&B URL where the sweep can be viewed."""
        project_url = self._project_url_base()
        if not all([project_url, self.sweep_id]):
            return ""

        return f"{project_url}/sweeps/{quote(self.sweep_id or '')}"

    @computed_field  # type: ignore[prop-decorator]
    @property
    def sync_dir(self) -> str:
        """The directory for storing the run's files."""
        name = f"{self.run_mode}-{self.timespec}-{self.run_id}"

        if self.x_sync_dir_suffix:
            name += f"-{self.x_sync_dir_suffix}"

        return _path_convert(self.wandb_dir, name)

    @computed_field  # type: ignore[prop-decorator]
    @property
    def sync_file(self) -> str:
        """Path to the append-only binary transaction log file."""
        return _path_convert(self.sync_dir, f"run-{self.run_id}.wandb")

    @computed_field  # type: ignore[prop-decorator]
    @property
    def sync_symlink_latest(self) -> str:
        """Path to the symlink to the most recent run's transaction log file."""
        return _path_convert(self.wandb_dir, "latest-run")

    @computed_field  # type: ignore[prop-decorator]
    @property
    def timespec(self) -> str:
        """The time specification for the run."""
        return self._start_datetime

    @computed_field  # type: ignore[prop-decorator]
    @property
    def wandb_dir(self) -> str:
        """Full path to the wandb directory."""
        if self.use_dot_wandb is None:
            use_dot = pathlib.Path(self.root_dir, ".wandb").exists()
        else:
            use_dot = self.use_dot_wandb

        dirname = ".wandb" if use_dot else "wandb"
        return str(pathlib.Path(self.root_dir, dirname).expanduser())

    # Methods to collect and update settings from different sources.
    #
    # The Settings class does not track the source of the settings,
    # so it is up to the developer to ensure that the settings are applied
    # in the correct order. Most of the updates are done in
    # wandb/sdk/wandb_setup.py::_WandbSetup._settings_setup.

    def read_system_settings(self) -> settings_file.SettingsFiles:
        """Read settings from the workspace and global settings files.

        The files are determined by the settings_system and settings_workspace
        settings.

        The resulting object is a snapshot of the system settings at the time
        this function is used and does not reflect the settings on this Settings
        object. It can be used to update the files, and it should be short-lived
        since it does not reflect external changes to the files.

        Updating the settings files does not update this Settings instance
        and vice versa.

        <!-- lazydoc-ignore -->
        """
        local_settings = pathlib.Path(self.settings_workspace)

        if self.settings_system:
            global_settings = pathlib.Path(self.settings_system)
        else:
            global_settings = None

        return settings_file.SettingsFiles(
            global_settings=global_settings,
            local_settings=local_settings,
        )

    def update_from_system_settings(self) -> None:
        """Load settings from the settings files.

        If settings files contain invalid settings, prints and suppresses
        the error.

        <!-- lazydoc-ignore -->
        """
        self._update_from_system_settings()

    def _update_from_system_settings(
        self,
        *,
        higher_priority_encoding: dict[str, Any] | None = None,
    ) -> dict[str, bool]:
        system_settings = self.read_system_settings()
        if not system_settings.sources:
            return {}

        source_string = _format_system_settings_sources(system_settings.sources)
        printed_sources = not (self.quiet or self.silent or env.is_silent())
        if printed_sources:
            wandb.termlog(f"Loading settings from {source_string}")

        higher_encoding = higher_priority_encoding or {}
        try:
            parsed_settings, encoding_overrides = _parse_system_settings(
                system_settings
            )
            if (
                encoding_overrides
                and not self._has_valid_history_value_encoding_updates(
                    encoding_overrides
                )
                and self._has_valid_history_value_encoding_updates(higher_encoding)
            ):
                self._validate_history_value_encoding_updates(
                    encoding_overrides | higher_encoding
                )
        except Exception as e:
            _report_system_settings_error(e, source_string, printed_sources)
            return {}

        # We parse and set in different steps so that we do not partially
        # apply a broken settings file.
        #
        # Note that this runs validation functions a second time, but we expect
        # them to succeed.
        self.update_from_settings(parsed_settings)
        if encoding_overrides and not higher_encoding:
            self.update_from_dict(encoding_overrides)
            return {}
        return encoding_overrides

    def _extract_env_var_updates(self, environ: dict[str, Any]) -> dict[str, Any]:
        env_prefix: str = "WANDB_"
        private_env_prefix: str = env_prefix + "_"
        special_env_var_names = {
            env.APP_URL: "app_url_override",
            "WANDB_SERVICE_TRANSPORT": "x_service_transport",
            env.DIR: "root_dir",
            env.NAME: "run_name",
            env.NOTES: "run_notes",
            env.TAGS: "run_tags",
            env.JOB_TYPE: "run_job_type",
            env.HTTP_TIMEOUT: "x_graphql_timeout_seconds",
            env.FILE_PUSHER_TIMEOUT: "x_file_transfer_timeout_seconds",
            env.USER_EMAIL: "email",
        }

        updates = {}
        for setting, value in environ.items():
            if not setting.startswith(env_prefix):
                continue

            if setting in special_env_var_names:
                key = special_env_var_names[setting]
            elif setting.startswith(private_env_prefix):
                key = "x_" + setting[len(private_env_prefix) :].lower()
            else:
                # otherwise, strip the prefix and convert to lowercase
                key = setting[len(env_prefix) :].lower()

            if key not in self.__dict__:
                continue

            if key in ("ignore_globs", "run_tags"):
                value = value.split(",")

            if value is None:
                continue

            updates[key] = value

        return updates

    def update_from_env_vars(self, environ: dict[str, Any]):
        """Update settings from environment variables.

        <!-- lazydoc-ignore -->
        """
        self.update_from_dict(self._extract_env_var_updates(environ))

    def update_from_system_environment(self):
        """Update settings from the system environment.

        <!-- lazydoc-ignore -->
        """
        # For code saving, only allow env var override if value from server is true, or
        # if no preference was specified.
        if (self.save_code is True or self.save_code is None) and (
            os.getenv(env.SAVE_CODE) is not None
            or os.getenv(env.DISABLE_CODE) is not None
        ):
            self.save_code = env.should_save_code()

        if os.getenv(env.DISABLE_GIT) is not None:
            self.disable_git = env.disable_git()

        # Attempt to get notebook information if not already set by the user
        if self._jupyter and (self.notebook_name is None or self.notebook_name == ""):
            meta = wandb.jupyter.notebook_metadata(self.silent)  # type: ignore
            self.x_jupyter_path = meta.get("path")
            self.x_jupyter_name = meta.get("name")
            self.x_jupyter_root = meta.get("root")
        elif (
            self._jupyter
            and self.notebook_name is not None
            and os.path.exists(self.notebook_name)
        ):
            self.x_jupyter_path = self.notebook_name
            self.x_jupyter_name = self.notebook_name
            self.x_jupyter_root = os.getcwd()
        elif self._jupyter:
            wandb.termwarn(
                "WANDB_NOTEBOOK_NAME should be a path to a notebook file, "
                f"couldn't find {self.notebook_name}.",
            )

        # host is populated by update_from_env_vars if the corresponding env
        # vars exist -- but if they don't, we'll fill them in here.
        if self.host is None:
            self.host = socket.gethostname()  # type: ignore

        _executable = (
            self.x_executable
            or os.environ.get(env._EXECUTABLE)
            or sys.executable
            or shutil.which("python3")
            or "python3"
        )
        self.x_executable = _executable

        if self.docker is None:
            self.docker = env.get_docker(util.image_id_from_k8s())

        # proceed if not in CLI mode
        if self.x_cli_only_mode:
            return

        program = self.program or self._get_program()

        if program is not None:
            self._setup_code_paths(program)
        else:
            program = "<python with no main file>"

        self.program = program

    def infer_git_root(self) -> None:
        """Infer the git root from the root_dir setting using GitRepo.

        <!-- lazydoc-ignore -->
        """
        if self.git_root is not None or self.disable_git:
            return

        from .lib.gitlib import GitRepo

        try:
            git_root = GitRepo(root=self.root_dir).root_dir
        except Exception:
            return

        if git_root is not None:
            self.git_root = str(git_root)

    def _validate_history_value_encoding_updates(
        self, encoding_updates: dict[str, Any]
    ) -> Self:
        return type(self).model_validate(
            {name: getattr(self, name) for name in type(self).model_fields}
            | encoding_updates
        )

    def _has_valid_history_value_encoding_updates(
        self, encoding_updates: dict[str, Any]
    ) -> bool:
        try:
            self._validate_history_value_encoding_updates(encoding_updates)
        except ValidationError:
            return False
        return True

    def update_from_dict(self, settings: dict[str, Any]) -> None:
        """Update settings from a dictionary.

        <!-- lazydoc-ignore -->
        """
        encoding_updates = {
            key: value
            for key, value in settings.items()
            if key in _HISTORY_VALUE_ENCODING_FIELDS and value is not None
        }
        candidate = None
        if encoding_updates:
            # Validate the final pair before applying either flag.
            candidate = self._validate_history_value_encoding_updates(encoding_updates)
        for key, value in dict(settings).items():
            if value is not None and key not in _HISTORY_VALUE_ENCODING_FIELDS:
                setattr(self, key, value)
        if candidate is not None:
            self.__dict__.update(
                {key: getattr(candidate, key) for key in encoding_updates}
            )
            self.__pydantic_fields_set__.update(encoding_updates)

    def update_from_settings(self, settings: Settings) -> None:
        """Update settings from another instance of `Settings`.

        <!-- lazydoc-ignore -->
        """
        d = {field: getattr(settings, field) for field in settings.model_fields_set}
        if d:
            self.update_from_dict(d)

    # Helper methods.

    def clone(self) -> Settings:
        """Returns a deep copy of self.

        This should be used instead of Pydantic's `model_copy()`, which is
        shallow, or `model_copy(deep=True)`, which breaks when certain settings
        are set to values that cannot be deep-copied.
        """
        return deepcopy(self)

    @override
    def __deepcopy__(self, memo: dict[int, Any] | None = None) -> Self:
        # "test_deepcopy_settings" checks that every field is either immutable,
        # marked safe to shallow copy, or marked safe to deep copy.
        return self.model_copy(
            update={
                key: deepcopy(getattr(self, key), memo=memo)
                for key in _DEEP_COPY_SETTINGS
                if key in self.model_fields_set
            }
        )

    def to_proto(self) -> wandb_settings_pb2.Settings:
        """Generate a protobuf representation of the settings.

        <!-- lazydoc-ignore -->
        """
        settings_proto = wandb_settings_pb2.Settings()
        for k, v in self.model_dump(exclude_none=True).items():
            if k in CLIENT_ONLY_SETTINGS:
                continue

            # Special case for x_stats_open_metrics_filters.
            if k == "x_stats_open_metrics_filters":
                if isinstance(v, (list, set, tuple)):
                    setting = getattr(settings_proto, k)
                    setting.sequence.value.extend(v)
                elif isinstance(v, dict):
                    setting = getattr(settings_proto, k)
                    for key, value in v.items():
                        for kk, vv in value.items():
                            setting.mapping.value[key].value[kk] = vv
                else:
                    raise TypeError(f"Unsupported type {type(v)} for setting {k}")
                continue

            # Special case for RunMoment fields.
            if k in ("fork_from", "resume_from"):
                run_moment = (
                    v
                    if isinstance(v, RunMoment)
                    else RunMoment(
                        run=v.get("run"),
                        value=v.get("value"),
                        metric=v.get("metric"),
                    )
                )
                getattr(settings_proto, k).CopyFrom(
                    wandb_settings_pb2.RunMoment(
                        run=run_moment.run,
                        value=run_moment.value,
                        metric=run_moment.metric,
                    )
                )
                continue

            if isinstance(v, bool):
                getattr(settings_proto, k).CopyFrom(BoolValue(value=v))
            elif isinstance(v, int):
                getattr(settings_proto, k).CopyFrom(Int32Value(value=v))
            elif isinstance(v, float):
                getattr(settings_proto, k).CopyFrom(DoubleValue(value=v))
            elif isinstance(v, str):
                getattr(settings_proto, k).CopyFrom(StringValue(value=v))
            elif isinstance(v, (list, set, tuple)):
                # we only support sequences of strings for now
                sequence = getattr(settings_proto, k)
                sequence.value.extend(v)
            elif isinstance(v, dict):
                mapping = getattr(settings_proto, k)
                for key, value in v.items():
                    # we only support dicts with string values for now
                    mapping.value[key] = value
            elif v is None:
                # None means that the setting value was not set.
                pass
            else:
                raise TypeError(f"Unsupported type {type(v)} for setting {k}")

        return settings_proto

    def _get_program(self) -> str | None:
        """Get the program that started the current process."""
        if self._jupyter:
            # If in a notebook, try to get the program from the notebook metadata.
            if self.notebook_name:
                return self.notebook_name

            if not self.x_jupyter_path:
                return self.program

            if self.x_jupyter_path.startswith("fileId="):
                return self.x_jupyter_name

            return self.x_jupyter_path

        # If not in a notebook, try to get the program from the environment
        # or the __main__ module for scripts run as `python -m ...`.
        program = os.getenv(env.PROGRAM)
        if program is not None:
            return program

        try:
            import __main__
        except ImportError:
            return None

        try:
            if __main__.__spec__ is None:
                python_args = __main__.__file__
            else:
                python_args = f"-m {__main__.__spec__.name}"
        except AttributeError:
            return None

        return python_args

    @staticmethod
    def _get_program_relpath(program: str, root: str | None = None) -> str | None:
        """Get the relative path to the program from the root directory."""
        if not program:
            return None

        root = root or os.getcwd()
        if not root:
            return None

        # For windows, if the root and program are on different drives,
        # os.path.relpath will raise a ValueError.
        if not filesystem.are_paths_on_same_drive(
            pathlib.Path(root), pathlib.Path(program)
        ):
            return None

        full_path_to_program = os.path.join(
            root, os.path.relpath(os.getcwd(), root), program
        )
        if os.path.exists(full_path_to_program):
            relative_path = os.path.relpath(full_path_to_program, start=root)
            if "../" in relative_path:
                return None
            return relative_path

        return None

    def _project_url_base(self) -> str:
        """Construct the base URL for the project."""
        if not all([self.entity, self.project]):
            return ""

        return f"{self.app_url}/{quote(self.entity or '')}/{quote(self.project or '')}"

    @staticmethod
    def _runmoment_preprocessor(
        val: RunMoment | str | None,
    ) -> RunMoment | None:
        """Preprocess the setting for forking or resuming a run."""
        if isinstance(val, RunMoment) or val is None:
            return val
        elif isinstance(val, str):
            return RunMoment.from_uri(val)

    def _setup_code_paths(self, program: str):
        """Sets the program_abspath and program_relpath settings."""
        if self._jupyter and self.x_jupyter_root:
            self._infer_code_paths_for_jupyter(program)
        else:
            self._infer_code_path_for_program(program)

    def _infer_code_path_for_program(self, program: str):
        """Finds the program's absolute and relative paths."""
        from .lib.gitlib import GitRepo

        try:
            root = (
                GitRepo().root_dir or os.getcwd()
                if not self.disable_git
                else os.getcwd()
            )
        except Exception:
            # if the git command fails, fall back to the current working directory
            root = os.getcwd()

        self.program_relpath = self.program_relpath or self._get_program_relpath(
            program, root
        )

        program_abspath = os.path.abspath(
            os.path.join(root, os.path.relpath(os.getcwd(), root), program)
        )

        if os.path.exists(program_abspath):
            self.program_abspath = program_abspath

    def _infer_code_paths_for_jupyter(self, program: str):
        """Find the notebook's absolute and relative paths.

        Since the notebook's execution environment
        is not the same as the current working directory.
        We utilize the metadata provided by the jupyter server.
        """
        if not self.x_jupyter_root or not program:
            return None

        self.program_abspath = os.path.abspath(
            os.path.join(self.x_jupyter_root, program)
        )
        self.program_relpath = program


def _format_system_settings_sources(sources: Sequence[pathlib.Path]) -> str:
    if len(sources) == 1:
        return str(sources[0])
    return "\n" + "\n".join(f"  {source}" for source in sources)


def _report_system_settings_error(
    error: Exception, source_string: str, printed_sources: bool
) -> None:
    if not printed_sources:
        wandb.termerror(f"Failed to load settings from {source_string}")

    if isinstance(error, ValidationError):
        # Pydantic ValidationErrors have detailed messages that we can
        # print without a stack trace.
        wandb.termerror(str(error))
    else:
        # For all other errors, we need to dump a stack trace to make
        # sure they're debuggable.
        tb = traceback.format_exception(type(error), error, error.__traceback__)
        wandb.termerror("".join(tb))


def _pop_history_value_encoding(values: dict[str, Any]) -> dict[str, Any]:
    return {
        key: values.pop(key) for key in _HISTORY_VALUE_ENCODING_FIELDS if key in values
    }


def _split_settings_encoding(
    settings: Settings | None,
) -> tuple[dict[str, Any], dict[str, Any]]:
    if settings is None:
        return {}, {}
    updates = {field: getattr(settings, field) for field in settings.model_fields_set}
    return updates, _pop_history_value_encoding(updates)


def _parse_settings_dict(
    values: dict[str, Any],
) -> tuple[Settings, dict[str, bool]]:
    """Validate a partial settings dict, deferring the history-encoding pair check.

    Returns a valid Settings instance without the history-encoding overrides and
    a dict of the explicitly provided history-encoding boolean values.
    """
    parsed = Settings.model_validate(
        values, context={_ALLOW_PARTIAL_HISTORY_ENCODING: True}
    )
    encoding_overrides = {
        field: getattr(parsed, field)
        for field in _HISTORY_VALUE_ENCODING_FIELDS
        if field in parsed.model_fields_set
    }
    if encoding_overrides:
        # Keep the returned Settings instance valid under subsequent
        # validate_assignment mutations.
        for field in encoding_overrides:
            parsed.__dict__[field] = Settings.model_fields[field].default
            parsed.__pydantic_fields_set__.discard(field)
    return parsed, encoding_overrides


def _parse_system_settings(
    system_settings: settings_file.SettingsFiles,
) -> tuple[Settings, dict[str, bool]]:
    """Validate settings from a settings file.

    Returns:
        A validated Settings object (without history-encoding overrides) and a
        dict of explicit history-encoding overrides from the files.

    Raises:
        ValidationError: on invalid data.
        Exception: arbitrary errors can occur when constructing Settings.
    """
    fields: dict[str, Any] = dict()

    value: object  # Can be transformed arbitrarily.
    for key, value in system_settings.all().items():
        if key == "ignore_globs":
            fields[key] = value.split(",")

        elif key == "anonymous":
            wandb.termwarn(
                "Deprecated setting 'anonymous' has no effect and will be"
                + " removed in a future version of wandb."
                + " Please delete it manually or by running `wandb login`"
                + " to avoid errors.",
                repeat=False,
            )
            fields[key] = deprecation.UNSET

        elif key in ("settings_system", "root_dir"):
            wandb.termwarn(
                f"Ignoring setting {key!r} which is not allowed in a settings file."
                + " Please delete it manually to avoid errors in the future."
            )

        else:
            fields[key] = value

    # NOTE: Field validators must raise ValueError for Pydantic to wrap them
    # in a ValidationError. Other kinds of errors will bubble up unaltered.
    #
    # Unfortunately, some validators return a UsageError, which has special
    # handling in the CLI and may require care to change.
    return _parse_settings_dict(fields)
