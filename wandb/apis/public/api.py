"""Use the Public API to export or update data that you have saved to W&B.

Before using this API, you'll want to log data from your script — check the
[Quickstart](https://docs.wandb.ai/models/quickstart) for more details.

You might use the Public API to
 - update metadata or metrics for an experiment after it has been completed,
 - pull down your results as a dataframe for post-hoc analysis in a Jupyter notebook, or
 - check your saved model artifacts for those tagged as `ready-to-deploy`.

For more on using the Public API, check out [our guide](https://docs.wandb.ai/models/track/public-api-guide).
"""

from __future__ import annotations

import json
import logging
import os
import urllib
from collections.abc import Iterator
from http import HTTPStatus
from typing import TYPE_CHECKING, Any, Literal

from pydantic import ValidationError
from typing_extensions import Unpack, overload

import wandb
from wandb import env
from wandb._analytics import tracked
from wandb._iterutils import one
from wandb.apis import public
from wandb.apis.normalize import normalize_exceptions
from wandb.apis.public.registries import Registries, Registry
from wandb.apis.public.service_api import ServiceApi
from wandb.apis.public.utils import (
    PathType,
    fetch_org_from_settings_or_entity,
    parse_org_from_registry_path,
)
from wandb.errors import UsageError
from wandb.errors.errors import UnsupportedError
from wandb.proto import wandb_api_pb2 as apb
from wandb.proto import wandb_internal_pb2 as pb
from wandb.proto.wandb_telemetry_pb2 import Deprecated
from wandb.sdk import wandb_login, wandb_setup
from wandb.sdk.artifacts._gqlutils import resolve_org_entity_name
from wandb.sdk.launch.utils import LAUNCH_DEFAULT_PROJECT
from wandb.sdk.lib import json_util, runid, wbauth
from wandb.sdk.lib.deprecation import warn_and_record_deprecation
from wandb.sdk.lib.service.service_connection import WandbApiFailedError

if TYPE_CHECKING:
    from wandb.automations import (
        Automation,
        Integration,
        NewAutomation,
        SlackIntegration,
        WebhookIntegration,
    )
    from wandb.automations._inputs import WriteAutomationsKwargs
    from wandb.sdk.artifacts.artifact import Artifact

    from .artifacts import (
        ArtifactCollection,
        ArtifactCollections,
        Artifacts,
        ArtifactType,
        ArtifactTypes,
    )
    from .organizations import Organization
    from .registries import (
        HuggingFaceImport,
        HuggingFaceImports,
        HuggingFaceImportState,
        HuggingFaceSource,
    )
    from .teams import Team
    from .users import User

logger = logging.getLogger(__name__)


def _api_error_status(error: WandbApiFailedError) -> int | None:
    if error.response is None or not error.response.http_status:
        return None
    return error.response.http_status


def _is_service_api_transport_error(error: BaseException | None) -> bool:
    """Whether the error is a transport failure (timeout or no HTTP response).

    Existence checks should re-raise these instead of returning False, since
    the caller never got an authoritative answer about whether the resource
    exists.
    """
    if not isinstance(error, WandbApiFailedError):
        return False
    status = _api_error_status(error)
    return status in {
        None,
        HTTPStatus.REQUEST_TIMEOUT.value,
        HTTPStatus.GATEWAY_TIMEOUT.value,
    }


class Api:
    """Used for querying the W&B server.

    Examples:
    ```python
    import wandb

    wandb.Api()
    ```
    """

    _HTTP_TIMEOUT = env.get_http_timeout(19)

    def __init__(
        self,
        overrides: dict[str, Any] | None = None,
        timeout: int | None = None,
        api_key: str | None = None,
    ) -> None:
        """Initialize the API.

        Args:
            overrides: You can set `base_url` if you are
                using a W&B server other than `https://api.forge.coreweave.com`. You can also
                set defaults for `entity`, `project`, and `run`.
            timeout: HTTP timeout in seconds for API requests. If not
                specified, the default timeout will be used.
            api_key: API key to use for authentication. If not provided,
                the API key from the current environment or configuration will be used.
                Prompts for an API key if none is provided
                or configured in the environment.
        """
        global_settings = wandb_setup.singleton().settings
        self.settings: dict[str, Any] = {
            "base_url": env.get_base_url(global_settings.base_url),
            "entity": env.get_entity(global_settings.entity),
            "project": env.get_project(global_settings.project),
            "organization": env.get_organization(global_settings.organization),
        }
        self.settings.update(overrides or {})
        self.settings["base_url"] = self.settings["base_url"].rstrip("/")

        if api_key:
            self._auth = wbauth.AuthApiKey(
                host=self.settings["base_url"],
                api_key=api_key,
            )
        else:
            self._auth = self._load_auth(base_url=self.settings["base_url"])

        base_url = self._auth.host.url

        if isinstance(self._auth, wbauth.AuthApiKey):
            self.api_key = self._auth.api_key
        else:
            self.api_key = None

        self._viewer = None
        self._projects = {}
        self._runs = {}
        self._sweeps = {}
        self._reports = {}
        self._default_entity = None
        self._timeout = timeout if timeout is not None else self._HTTP_TIMEOUT
        proxies = self.settings.get("_proxies") or json.loads(
            os.environ.get("WANDB__PROXIES", "{}")
        )
        settings = wandb_setup.singleton().settings.clone()
        wbauth.set_auth_settings(settings, self._auth)
        settings.base_url = base_url
        extra_headers = dict(settings.x_extra_http_headers or {})
        # Preserve the legacy Public API transport behavior while routing
        # GraphQL through wandb-core. The backend gates admin-capable access
        # and first-party fields (e.g. a user's `apiKeys`) on a recognized
        # "W&B Public Client" User-Agent; wandb-core's default "wandb-core"
        # User-Agent would otherwise be rejected with "relogin required".
        extra_headers["Use-Admin-Privileges"] = "true"
        extra_headers["User-Agent"] = f"W&B Public Client {wandb.__version__}"
        settings.x_extra_http_headers = extra_headers
        if http_proxy := proxies.get("http"):
            settings.http_proxy = http_proxy
        if https_proxy := proxies.get("https"):
            settings.https_proxy = https_proxy
        self._service_api: ServiceApi = ServiceApi(
            settings=settings,
            timeout=self._timeout,
        )

        if isinstance(self._auth, wbauth.AuthApiKey):
            wandb_login._verify_login(self._auth, service_api=self._service_api)

    def _load_auth(self, base_url: str) -> wbauth.Auth:
        """Load or prompt for authentication credentials."""
        auth = wbauth.authenticate_session(
            host=base_url,
            source="wandb.Api()",
            no_offline=True,
            input_timeout=wandb_setup.singleton().settings.login_timeout,
            update_session=False,
        )

        if not auth:
            raise UsageError(
                "No authentication configured. Use `wandb login` to log in."
            )

        return auth

    def _resolve_org_entity_name(
        self,
        *,
        non_org_entity: str | None,
        org_or_entity: str | None = None,
    ) -> str:
        return resolve_org_entity_name(
            self._service_api,
            non_org_entity=non_org_entity,
            org_or_entity=org_or_entity,
        )

    def create_project(self, name: str, entity: str) -> None:
        """Create a new project.

        Args:
            name: The name of the new project.
            entity: The entity of the new project.
        """
        from wandb.apis._generated import CREATE_PROJECT_GQL, UpsertModelInput

        gql_input = UpsertModelInput(name=name, entity_name=entity)
        self._service_api.execute_graphql(
            CREATE_PROJECT_GQL,
            {"input": gql_input.model_dump()},
        )

    def create_run(
        self,
        *,
        run_id: str | None = None,
        project: str | None = None,
        entity: str | None = None,
    ) -> public.Run:
        """Create a new run.

        Args:
            run_id: The ID to assign to the run. If not specified, W&B
                creates a random ID.
            project: The project where to log the run to. If no project is specified,
                log the run to a project called "Uncategorized".
            entity: The entity that owns the project. If no entity is
                specified, log the run to the default entity.

        Returns:
            The newly created `Run`.
        """
        if entity is None:
            entity = self.default_entity
        return self._create_run(run_id=run_id, project=project, entity=entity)

    def _create_run(
        self,
        *,
        run_id: str | None = None,
        project: str | None = None,
        entity: str | None = None,
        state: Literal["running", "pending"] = "running",
    ) -> public.Run:
        run_id = run_id or runid.generate_id()
        project = project or self.settings.get("project") or "uncategorized"
        mutation = """
        mutation UpsertBucket($project: String, $entity: String, $name: String!, $state: String) {
            upsertBucket(input: {modelName: $project, entityName: $entity, name: $name, state: $state}) {
                bucket {
                    project {
                        name
                        entity { name }
                    }
                    id
                    name
                }
                inserted
            }
        }
        """
        variables = {
            "entity": entity,
            "project": project,
            "name": run_id,
            "state": state,
        }
        res = self._service_api.execute_graphql(
            mutation,
            variables,
        )
        res = res["upsertBucket"]["bucket"]
        return public.Run(
            self._service_api,
            res["project"]["entity"]["name"],
            res["project"]["name"],
            res["name"],
            {
                "id": res["id"],
                "config": "{}",
                "systemMetrics": "{}",
                "summaryMetrics": "{}",
                "tags": [],
                "description": None,
                "notes": None,
                "state": state,
            },
            lazy=False,  # Created runs should have full data available immediately
            api_key=self.api_key,
        )

    def create_run_queue(
        self,
        name: str,
        type: public.RunQueueResourceType,
        entity: str | None = None,
        prioritization_mode: public.RunQueuePrioritizationMode | None = None,
        config: dict | None = None,
        template_variables: dict | None = None,
    ) -> public.RunQueue:
        """Create a new run queue in W&B Launch.

        Args:
            name: Name of the queue to create
            type: Type of resource to be used for the queue. One of
                "local-container", "local-process", "kubernetes","sagemaker",
                or "gcp-vertex".
            entity: Name of the entity to create the queue. If `None`, use
                the configured or default entity.
            prioritization_mode: Version of prioritization to use.
                Either "V0" or `None`.
            config: Default resource configuration to be used for the queue.
                Use handlebars (eg. `{{var}}`) to specify template variables.
            template_variables: A dictionary of template variable schemas to
                use with the config.

        Returns:
            The newly created `RunQueue`.

        Raises:
            `ValueError` if any of the parameters are invalid
            `wandb.Error` on wandb API errors
        """
        # TODO(np): Need to check server capabilities for this feature
        # 0. assert params are valid/normalized
        if entity is None:
            entity = self.settings["entity"] or self.default_entity
            if entity is None:
                raise ValueError(
                    "entity must be passed as a parameter, or set in settings"
                )

        if len(name) == 0:
            raise ValueError("name must be non-empty")
        if len(name) > 64:
            raise ValueError("name must be less than 64 characters")

        if type not in [
            "local-container",
            "local-process",
            "kubernetes",
            "sagemaker",
            "gcp-vertex",
        ]:
            raise ValueError(
                "resource_type must be one of 'local-container', 'local-process', 'kubernetes', 'sagemaker', or 'gcp-vertex'"
            )

        if prioritization_mode:
            prioritization_mode = prioritization_mode.upper()
            if prioritization_mode not in ["V0"]:
                raise ValueError("prioritization_mode must be 'V0' if present")

        if config is None:
            config = {}

        # 1. create required default launch project in the entity
        self.create_project(LAUNCH_DEFAULT_PROJECT, entity)

        # 2. create default resource config, receive config id
        config_json = json_util.dumps({"resource_args": {type: config}})
        template_variables_json = (
            json_util.dumps(template_variables) if template_variables else "{}"
        )

        response = self._service_api.send_api_request(
            apb.ApiRequest(
                run_queue_operation_request=apb.RunQueueOperationRequest(
                    create_default_resource_config_request=apb.CreateDefaultResourceConfigRequest(
                        entity_name=entity,
                        resource=type,
                        config=config_json,
                        template_variables=template_variables_json,
                    )
                )
            )
        )
        create_config_result = response.run_queue_operation_response.create_default_resource_config_response
        if not create_config_result.success:
            raise wandb.Error("failed to create default resource config")
        config_id = create_config_result.default_resource_config_id

        # 3. create run queue
        response = self._service_api.send_api_request(
            apb.ApiRequest(
                run_queue_operation_request=apb.RunQueueOperationRequest(
                    create_run_queue_request=apb.CreateRunQueueRequest(
                        entity=entity,
                        project=LAUNCH_DEFAULT_PROJECT,
                        queue_name=name,
                        access="PROJECT",
                        default_resource_config_id=config_id,
                        prioritization_mode=prioritization_mode,
                    )
                )
            )
        )
        create_queue_result = (
            response.run_queue_operation_response.create_run_queue_response
        )
        if not create_queue_result.success:
            raise wandb.Error("failed to create run queue")

        return public.RunQueue(
            self._service_api,
            name=name,
            entity=entity,
            prioritization_mode=prioritization_mode,
            _access="PROJECT",
            _default_resource_config_id=config_id,
            _default_resource_config=config,
            api_key=self.api_key,
        )

    def create_custom_chart(
        self,
        entity: str,
        name: str,
        display_name: str,
        spec_type: Literal["vega2"],
        access: Literal["private", "public"],
        spec: str | dict,
    ) -> str:
        """Create a custom chart preset and return its id.

        Args:
            entity: The entity (user or team) that owns the chart
            name: Unique identifier for the chart preset
            display_name: Human-readable name shown in the UI
            spec_type: Type of specification. Must be "vega2" for Vega-Lite v2 specifications.
            access: Access level for the chart:
                - "private": Chart is only accessible to the entity that created it
                - "public": Chart is publicly accessible
            spec: The Vega/Vega-Lite specification as a dictionary or JSON string

        Returns:
            The ID of the created chart preset in the format "entity/name"

        Raises:
            wandb.Error: If chart creation fails
            UnsupportedError: If the server doesn't support custom charts

        Example:
            ```python
            import wandb

            api = wandb.Api()

            # Define a simple bar chart specification
            vega_spec = {
                "$schema": "https://vega.github.io/schema/vega-lite/v6.json",
                "mark": "bar",
                "data": {"name": "wandb"},
                "encoding": {
                    "x": {"field": "${field:x}", "type": "ordinal"},
                    "y": {"field": "${field:y}", "type": "quantitative"},
                },
            }

            # Create the custom chart
            chart_id = api.create_custom_chart(
                entity="my-team",
                name="my-bar-chart",
                display_name="My Custom Bar Chart",
                spec_type="vega2",
                access="private",
                spec=vega_spec,
            )

            # Use with wandb.plot_table()
            chart = wandb.plot_table(
                vega_spec_name=chart_id,
                data_table=my_table,
                fields={"x": "category", "y": "value"},
            )
            ```
        """
        # Convert user-facing lowercase access to backend uppercase
        backend_access = access.upper()
        spec_json = spec if isinstance(spec, str) else json.dumps(spec)

        response = self._service_api.send_api_request(
            apb.ApiRequest(
                create_custom_chart_request=apb.CreateCustomChartRequest(
                    entity=entity,
                    name=name,
                    display_name=display_name,
                    spec_type=spec_type,
                    access=backend_access,
                    spec=spec_json,
                )
            )
        )
        return response.create_custom_chart_response.chart_id

    def upsert_run_queue(
        self,
        name: str,
        resource_config: dict,
        resource_type: public.RunQueueResourceType,
        entity: str | None = None,
        template_variables: dict | None = None,
        external_links: dict | None = None,
        prioritization_mode: public.RunQueuePrioritizationMode | None = None,
    ):
        """Upsert a run queue in W&B Launch.

        Args:
            name: Name of the queue to create
            entity: Optional name of the entity to create the queue. If `None`,
                use the configured or default entity.
            resource_config: Optional default resource configuration to be used
                for the queue. Use handlebars (eg. `{{var}}`) to specify
                template variables.
            resource_type: Type of resource to be used for the queue. One of
                "local-container", "local-process", "kubernetes", "sagemaker",
                or "gcp-vertex".
            template_variables: A dictionary of template variable schemas to
                be used with the config.
            external_links: Optional dictionary of external links to be used
                with the queue.
            prioritization_mode: Optional version of prioritization to use.
                Either "V0" or None

        Returns:
            The upserted `RunQueue`.

        Raises:
            ValueError if any of the parameters are invalid
            wandb.Error on wandb API errors
        """
        if entity is None:
            entity = self.settings["entity"] or self.default_entity
            if entity is None:
                raise ValueError(
                    "entity must be passed as a parameter, or set in settings"
                )

        if len(name) == 0:
            raise ValueError("name must be non-empty")
        if len(name) > 64:
            raise ValueError("name must be less than 64 characters")

        prioritization_mode = prioritization_mode or "DISABLED"
        prioritization_mode = prioritization_mode.upper()
        if prioritization_mode not in ["V0", "DISABLED"]:
            raise ValueError(
                "prioritization_mode must be 'V0' or 'DISABLED' if present"
            )

        if resource_type not in [
            "local-container",
            "local-process",
            "kubernetes",
            "sagemaker",
            "gcp-vertex",
        ]:
            raise ValueError(
                "resource_type must be one of 'local-container', 'local-process', 'kubernetes', 'sagemaker', or 'gcp-vertex'"
            )

        self.create_project(LAUNCH_DEFAULT_PROJECT, entity)
        # User provides external_links as a dict with name: url format
        # but backend stores it as a list of dicts with url and label keys.
        external_links = external_links or {}
        external_links = {
            "links": [
                {
                    "label": key,
                    "url": value,
                }
                for key, value in external_links.items()
            ]
        }
        response = self._service_api.send_api_request(
            apb.ApiRequest(
                run_queue_operation_request=apb.RunQueueOperationRequest(
                    upsert_run_queue_request=apb.UpsertRunQueueRequest(
                        entity_name=entity,
                        project_name=LAUNCH_DEFAULT_PROJECT,
                        queue_name=name,
                        resource_type=resource_type,
                        resource_config=json.dumps(
                            {"resource_args": {resource_type: resource_config}}
                        ),
                        external_links=(
                            json.dumps(external_links) if external_links else None
                        ),
                        prioritization_mode=prioritization_mode,
                        template_variables=(
                            json.dumps(template_variables)
                            if template_variables
                            else None
                        ),
                    )
                )
            )
        )
        upsert_run_queue_result = (
            response.run_queue_operation_response.upsert_run_queue_response
        )

        if not upsert_run_queue_result.success:
            raise wandb.Error("failed to create run queue")
        schema_errors = upsert_run_queue_result.config_schema_validation_errors
        for error in schema_errors:
            wandb.termwarn(f"resource config validation: {error}")

        return public.RunQueue(
            self._service_api,
            name=name,
            entity=entity,
            api_key=self.api_key,
        )

    def create_user(self, email: str, admin: bool | None = False) -> User:
        """Create a new user.

        Args:
            email: The email address of the user.
            admin: Set user as a global instance administrator.

        Returns:
            A `User` object.
        """
        from .users import User

        return User.create(self, email, admin)

    def sync_tensorboard(self, root_dir, run_id=None, project=None, entity=None):
        """Sync a local directory containing tfevent files to wandb."""
        from wandb.sync import SyncManager  # TODO: circular import madness

        run_id = run_id or runid.generate_id()
        project = project or self.settings.get("project") or "uncategorized"
        entity = entity or self.default_entity
        # TODO: pipe through log_path to inform the user how to debug
        sm = SyncManager(
            project=project,
            entity=entity,
            run_id=run_id,
            mark_synced=False,
            app_url=self._service_api.app_url,
            view=False,
            verbose=False,
            sync_tensorboard=True,
        )
        sm.add(root_dir)
        sm.start()
        while not sm.is_done():
            _ = sm.poll()
        return self.run("/".join([entity, project, run_id]))

    @property
    def user_agent(self) -> str:
        """Returns W&B public user agent."""
        return "W&B Public Client {}".format(wandb.__version__)

    @property
    def default_entity(self) -> str | None:
        """Returns the default W&B entity."""
        from wandb.apis._generated import GET_DEFAULT_ENTITY_GQL, GetDefaultEntity

        if self._default_entity is None:
            result = self._service_api.execute_graphql(
                GET_DEFAULT_ENTITY_GQL,
                parse=GetDefaultEntity.model_validate_json,
            )
            if (viewer := result.viewer) and (entity := viewer.entity):
                self._default_entity = entity
        return self._default_entity

    @property
    def viewer(self) -> User:
        """Returns the viewer object.

        Raises:
            ValueError: If viewer data is not able to be fetched from W&B.
            WandbApiFailedError: If an error occurs while making the GraphQL request.
        """
        from wandb.apis._generated import GET_VIEWER_GQL, GetViewer

        from .users import User

        if self._viewer is None:
            result = self._service_api.execute_graphql(
                GET_VIEWER_GQL,
                parse=GetViewer.model_validate_json,
            )
            if (viewer := result.viewer) is None:
                msg = "Unable to fetch user data from W&B, please verify your API key is valid."
                raise ValueError(msg)
            self._viewer = User(
                self._service_api, viewer.model_dump(), api_key=self.api_key
            )
            self._default_entity = self._viewer.entity
        return self._viewer

    def flush(self):
        """Flush the local cache.

        The api object keeps a local cache of runs, so if the state of the run
        may change while executing your script you must clear the local cache
        with `api.flush()` to get the latest values associated with the run.
        """
        self._runs = {}

    def from_path(self, path: str):
        """Return a run, sweep, project or report from a path.

        Args:
            path: The path to the project, run, sweep or report

        Returns:
            A `Project`, `Run`, `Sweep`, or `BetaReport` instance.

        Raises:
            `wandb.Error` if path is invalid or the object doesn't exist.

        Examples:
        In the proceeding code snippets "project", "team", "run_id", "sweep_id",
        and "report_name" are placeholders for the project, team, run ID,
        sweep ID, and the name of a specific report, respectively.

        ```python
        import wandb

        api = wandb.Api()

        project = api.from_path("project")
        team_project = api.from_path("team/project")
        run = api.from_path("team/project/runs/run_id")
        sweep = api.from_path("team/project/sweeps/sweep_id")
        report = api.from_path("team/project/reports/report_name")
        ```
        """
        parts = path.strip("/ ").split("/")
        if len(parts) == 1:
            return self.project(path)
        elif len(parts) == 2:
            return self.project(parts[1], parts[0])
        elif len(parts) == 3:
            return self.run(path)
        elif len(parts) == 4:
            if parts[2].startswith("run"):
                return self.run(path)
            elif parts[2].startswith("sweep"):
                return self.sweep(path)
            elif parts[2].startswith("report"):
                return self._report_from_path_parts(parts)
        raise wandb.Error(
            "Invalid path, should be TEAM/PROJECT/TYPE/ID where TYPE is runs, sweeps, or reports"
        )

    def _report_from_path_parts(self, parts: list[str]) -> public.BetaReport:
        if "--" not in parts[-1]:
            if "-" in parts[-1]:
                raise wandb.Error(
                    "Invalid report path, should be team/project/reports/Name--XXXX"
                )
            else:
                parts[-1] = "--" + parts[-1]
        name, id = parts[-1].split("--")
        return public.BetaReport(
            self._service_api,
            {
                "displayName": urllib.parse.unquote(name.replace("-", " ")),
                "id": id,
                "spec": "{}",
            },
            parts[0],
            parts[1],
        )

    def _parse_project_path(self, path):
        """Return project and entity for project specified by path."""
        project = self.settings["project"] or "uncategorized"
        entity = self.settings["entity"] or self.default_entity
        if path is None:
            return entity, project
        parts = path.split("/", 1)
        if len(parts) == 1:
            return entity, path
        return parts

    def _parse_path(self, path: str) -> tuple[str, str, str]:
        """Parse url, filepath, or docker paths.

        Allows paths in the following formats:
        - entity/project/runs/id (URL)
        - entity/project/id
        - entity/project:id (Docker style)
        - project/id
        - project:id
        - id (cannot contain colons)

        The path may also start with /runs/ or /sweeps/.

        Returns:
            A tuple with the extracted (entity, project, id).

        Raises:
            ValueError: If the path is in an invalid format or is missing
                an entity that is not otherwise provided.
        """
        # NOTE: This may result in a GQL call. Ideally we'd only access
        # `self.default_entity` lazily, but changing this requires care as it
        # changes when `self._default_entity` is cached and could impact other
        # code.
        entity: str | None = self.settings["entity"] or self.default_entity
        project: str | None = self.settings["project"]

        input_path = path
        path = path.replace("/runs/", "/")
        path = path.replace("/sweeps/", "/")
        path = path.strip("/ ")  # slashes and spaces

        parts = path.split("/")

        entity, project, id = self._parse_path_parts(parts, entity, project)

        # Ignore whitespace.
        entity = entity and entity.strip()
        project = project and project.strip()
        id = id and id.strip()

        if not entity:
            raise ValueError(f"Invalid path: {input_path!r} (missing entity)")
        if not project:
            raise ValueError(f"Invalid path: {input_path!r} (missing project)")
        if not id:
            raise ValueError(f"Invalid path: {input_path!r}")

        return entity, project, id

    @staticmethod
    def _parse_path_parts(
        parts: list[str], entity: str | None, project: str | None
    ) -> tuple[str | None, str | None, str | None]:
        id: str | None = None

        # "entity/project/runs/id"
        if len(parts) == 4 and parts[2] == "runs":
            entity, project, id = parts[0], parts[1], parts[3]

        # "entity/project/id"
        elif len(parts) == 3:
            entity, project, id = parts[0], parts[1], parts[2]

        elif len(parts) == 2:
            # "entity/project:id"
            if ":" in parts[1]:
                entity = parts[0]
                project, id = parts[1].split(":", maxsplit=1)

            # "project/id"
            else:
                project, id = parts[0], parts[1]

        elif len(parts) == 1 and parts[0]:  # Don't match the empty string.
            # "project:id"
            if ":" in parts[0]:
                project, id = parts[0].split(":", maxsplit=1)

            # "id"
            else:
                id = parts[0]

        return entity, project, id

    @overload
    def _parse_artifact_path(self, path: None) -> tuple[str | None, str]: ...
    @overload
    def _parse_artifact_path(self, path: str) -> tuple[str | None, str, str]: ...

    def _parse_artifact_path(self, path: str | None) -> tuple[str | None, ...]:
        """Return project, entity and artifact name for project specified by path."""
        from wandb.sdk.artifacts._validators import ArtifactPath

        project = self.settings["project"] or "uncategorized"
        entity = self.settings["entity"] or self.default_entity
        if path is None:
            return entity, project

        parsed = ArtifactPath.from_str(path)
        parsed = parsed.with_defaults(prefix=entity, project=project)
        return parsed.prefix, parsed.project, parsed.name

    def projects(
        self, entity: str | None = None, per_page: int = 200
    ) -> public.Projects:
        """Get projects for a given entity.

        Args:
            entity: Name of the entity requested.  If None, will fall back to
                the default entity passed to `Api`.  If no default entity,
                will raise a `ValueError`.
            per_page: Sets the page size for query pagination.
                Usually there is no reason to change this.

        Returns:
            A `Projects` object which is an iterable collection of `Project`objects.
        """
        if entity is None:
            entity = self.settings["entity"] or self.default_entity
            if entity is None:
                raise ValueError(
                    "entity must be passed as a parameter, or set in settings"
                )
        if entity not in self._projects:
            self._projects[entity] = public.Projects(
                self._service_api,
                entity,
                per_page=per_page,
            )
        return self._projects[entity]

    def project(self, name: str, entity: str | None = None) -> public.Project:
        """Return the `Project` with the given name (and entity, if given).

        Args:
            name: The project name.
            entity: Name of the entity requested.  If None, will fall back to the
                default entity passed to `Api`.  If no default entity, will
                raise a `ValueError`.

        Returns:
            A `Project` object.
        """
        from wandb.sdk.artifacts._validators import is_artifact_registry_project

        # For registry artifacts, capture potential org user inputted before resolving entity
        org = entity if is_artifact_registry_project(name) else ""

        if entity is None:
            entity = self.settings["entity"] or self.default_entity

        # For registry artifacts, resolve org-based entity
        if is_artifact_registry_project(name):
            settings_entity = self.settings["entity"] or self.default_entity
            entity = self._resolve_org_entity_name(
                non_org_entity=settings_entity,
                org_or_entity=org,
            )
        return public.Project(self._service_api, entity, name, {})

    def reports(
        self, path: str = "", name: str | None = None, per_page: int = 50
    ) -> public.Reports:
        """Get reports for a given project path.

        Note: `wandb.Api.reports()` API is in beta and will likely change in
        future releases.

        Args:
            path: The path to the project the report resides in. Specify the
                entity that created the project as a prefix followed by a
                forward slash.
            name: Name of the report requested.
            per_page: Sets the page size for query pagination.
                Usually there is no reason to change this.

        Returns:
            A `Reports` object which is an iterable collection of
                `BetaReport` objects.

        Examples:
        ```python
        import wandb

        wandb.Api.reports("entity/project")
        ```
        """
        entity, project, _ = self._parse_path(path + "/fake_run")

        if name:
            name = urllib.parse.unquote(name)
            key = "/".join([entity, project, str(name)])
        else:
            key = "/".join([entity, project])

        if key not in self._reports:
            self._reports[key] = public.Reports(
                self._service_api,
                public.Project(
                    self._service_api,
                    entity,
                    project,
                    {},
                ),
                name=name,
                per_page=per_page,
            )
        return self._reports[key]

    def create_team(self, team: str, admin_username: str | None = None) -> Team:
        """Create a new team.

        For W&B Multi-tenant Cloud users, set the Default API organization in
        your user settings in the W&B UI before calling `create_team()`.
        This setting determines the organization the new team will belong to.

        Args:
            team: The name of the team.
            admin_username: Username of the admin user of the team.
                Defaults to the current user.

        Returns:
            A `Team` object.
        """
        from .teams import Team

        return Team.create(self, team, admin_username)

    def team(self, team: str) -> Team:
        """Return the matching `Team` with the given name.

        Args:
            team: The name of the team.

        Returns:
            A `Team` object.
        """
        from .teams import Team

        return Team(self._service_api, team)

    @normalize_exceptions
    def organization(self, name: str | None = None) -> Organization:
        """Return the matching `Organization`.

        Args:
            name: The name of the organization. If omitted, this method will
                attempt to infer and return the current default organization.

        Returns:
            An `Organization` object.
        """
        from wandb.sdk.artifacts._generated import (
            FETCH_ORGANIZATION_GQL,
            FetchOrganization,
        )
        from wandb.sdk.artifacts._gqlutils import resolve_org_name

        from .organizations import Organization

        # If needed, try to infer the default org name, following similar fallback
        # logic already used elsewhere (eg `resolve_org_entity_name`).
        if not (org_name := (name or self.settings.get("organization"))):
            org_name = resolve_org_name(
                self._service_api,
                non_org_entity=self.settings.get("entity") or self.default_entity,
            )

        result = self._service_api.execute_graphql(
            FETCH_ORGANIZATION_GQL,
            variables={"org": org_name},
            parse=FetchOrganization.model_validate_json,
        )
        if (org := result.organization) is None:
            raise ValueError(f"Organization {org_name!r} not found.")
        return Organization(self._service_api, **org.model_dump())

    def user(self, username_or_email: str) -> User | None:
        """Return a user from a username or email address.

        This function only works for local administrators. Use `api.viewer`
            to get your own user object.

        Args:
            username_or_email: The username or email address of the user.

        Returns:
            A `User` object or None if a user is not found.
        """
        from wandb.apis._generated import SEARCH_USERS_GQL, SearchUsers

        from .users import User

        result = self._service_api.execute_graphql(
            SEARCH_USERS_GQL,
            variables={"query": username_or_email},
            parse=SearchUsers.model_validate_json,
        )
        if not (conn := result.users) or not (edges := conn.edges):
            return None
        if len(edges) > 1:
            msg = f"Found multiple users, returning the first user matching {username_or_email!r}"
            wandb.termwarn(msg)
        return User(self._service_api, edges[0].node.model_dump(), api_key=self.api_key)

    def users(self, username_or_email: str) -> list[User]:
        """Return all users from a partial username or email address query.

        This function only works for local administrators. Use `api.viewer`
            to get your own user object.

        Args:
            username_or_email: The prefix or suffix of the user you want to find.

        Returns:
            An array of `User` objects.
        """
        from wandb.apis._generated import SEARCH_USERS_GQL, SearchUsers

        from .users import User

        result = self._service_api.execute_graphql(
            SEARCH_USERS_GQL,
            variables={"query": username_or_email},
            parse=SearchUsers.model_validate_json,
        )
        if not ((conn := result.users) and (edges := conn.edges)):
            return []
        return [
            User(self._service_api, edge.node.model_dump(), api_key=self.api_key)
            for edge in edges
        ]

    def runs(
        self,
        path: str | None = None,
        filters: dict[str, Any] | None = None,
        order: str = "+created_at",
        per_page: int = 50,
        include_sweeps: bool = False,
        lazy: bool = True,
    ):
        """Returns a `Runs` object, which lazily iterates over `Run` objects.

        Fields you can filter by include:
        - `createdAt`: The timestamp when the run was created. (in ISO 8601 format, e.g. "2023-01-01T12:00:00Z")
        - `displayName`: The human-readable display name of the run. (e.g. "eager-fox-1")
        - `duration`: The total runtime of the run in seconds.
        - `group`: The group name used to organize related runs together.
        - `host`: The hostname where the run was executed.
        - `jobType`: The type of job or purpose of the run.
        - `name`: The unique identifier of the run. (e.g. "a1b2cdef")
        - `state`: The current state of the run.
        - `tags`: The tags associated with the run.
        - `username`: The username of the user who initiated the run

        Additionally, you can filter by items in the run config or summary metrics.
        Such as `config.experiment_name`, `summary_metrics.loss`, etc.

        For more complex filtering, you can use MongoDB query operators.
        For details, see: https://docs.mongodb.com/manual/reference/operator/query
        The following operations are supported:
        - `$and`
        - `$or`
        - `$nor`
        - `$eq`
        - `$ne`
        - `$gt`
        - `$gte`
        - `$lt`
        - `$lte`
        - `$in`
        - `$nin`
        - `$exists`
        - `$regex`

        Args:
            path: (str) path to project, should be in the form: "entity/project"
            filters: (dict) queries for specific runs using the MongoDB query language.
                You can filter by run properties such as config.key, summary_metrics.key, state, entity, createdAt, etc.
                For example: `{"config.experiment_name": "foo"}` would find runs with a config entry
                    of experiment name set to "foo"
            order: (str) Order can be `created_at`, `heartbeat_at`, `config.*.value`, or `summary_metrics.*`.
                If you prepend order with a + order is ascending (default).
                If you prepend order with a - order is descending.
                The default order is run.created_at from oldest to newest.
            per_page: (int) Sets the page size for query pagination.
            include_sweeps: (bool) Whether to eagerly fetch the sweep object in each run result.
            lazy: (bool) Whether to use lazy loading for faster performance.
                When True (default), only essential run metadata is loaded initially.
                Heavy fields like config, summaryMetrics, and systemMetrics are loaded
                on-demand when accessed. Set to False for full data upfront.

        Returns:
            A `Runs` object, which is an iterable collection of `Run` objects.

        Examples:
        ```python
        import wandb
        from wandb.apis.public import Api

        # Find runs in project where config.experiment_name has been set to "foo"
        Api.runs(path="my_entity/project", filters={"config.experiment_name": "foo"})
        ```

        ```python
        # Find runs in project where config.experiment_name has been set to "foo" or "bar"
        Api.runs(
            path="my_entity/project",
            filters={
                "$or": [
                    {"config.experiment_name": "foo"},
                    {"config.experiment_name": "bar"},
                ]
            },
        )
        ```

        ```python
        # Find runs in project where config.experiment_name matches a regex
        Api.runs(
            path="my_entity/project",
            filters={"config.experiment_name": {"$regex": "b.*"}},
        )
        ```

        Note:
            Regular expressions use Google's RE2 syntax:
            https://github.com/google/re2/wiki/Syntax

        ```python
        # Find runs in project where the run name matches a regex
        Api.runs(
            path="my_entity/project", filters={"display_name": {"$regex": "^foo.*"}}
        )
        ```

        ```python
        # Find runs in project sorted by ascending loss
        Api.runs(path="my_entity/project", order="+summary_metrics.loss")
        ```
        """
        entity, project = self._parse_project_path(path)
        filters = filters or {}
        key = (path or "") + str(filters) + str(order)

        # Check if we have cached results
        if self._runs.get(key):
            cached_runs = self._runs[key]
            # If requesting full data but cached data is lazy, upgrade it
            if not lazy and cached_runs._lazy:
                cached_runs.upgrade_to_full()
            return cached_runs

        # Create new Runs object
        self._runs[key] = public.Runs(
            self._service_api,
            entity,
            project,
            filters=filters,
            order=order,
            per_page=per_page,
            include_sweeps=include_sweeps,
            lazy=lazy,
            api_key=self.api_key,
        )
        return self._runs[key]

    @normalize_exceptions
    def run(self, path: str = "") -> public.Run:
        """Return a single run by parsing path in the form `entity/project/run_id`.

        Args:
            path: Path to run in the form `entity/project/run_id`.
                If `api.entity` is set, this can be in the form `project/run_id`
                and if `api.project` is set this can just be the run_id.

        Returns:
            A `Run` object.

        Raises:
            RunNotFoundError: If a run is not found,
                or run data is not able to be loaded.
        """
        entity, project, run_id = self._parse_path(path)
        if not self._runs.get(path):
            # Individual runs should load full data by default
            self._runs[path] = public.Run(
                self._service_api,
                entity,
                project,
                run_id,
                lazy=False,
                api_key=self.api_key,
            )
        return self._runs[path]

    def queued_run(
        self,
        entity: str,
        project: str,
        queue_name: str,
        run_queue_item_id: str,
        project_queue=None,
        priority=None,
    ):
        """Return a single queued run based on the path.

        Parses paths of the form `entity/project/queue_id/run_queue_item_id`.
        """
        return public.QueuedRun(
            self._service_api,
            entity,
            project,
            queue_name,
            run_queue_item_id,
            project_queue=project_queue,
            priority=priority,
            api_key=self.api_key,
        )

    def run_queue(
        self,
        entity: str,
        name: str,
    ):
        """Return the named `RunQueue` for entity.

        See `Api.create_run_queue` for more information on how to create a run queue.
        """
        return public.RunQueue(
            self._service_api,
            name,
            entity,
            api_key=self.api_key,
        )

    @normalize_exceptions
    def sweep(self, path=""):
        """Return a sweep by parsing path in the form `entity/project/sweep_id`.

        Args:
            path: Path to sweep in the form entity/project/sweep_id.
                If `api.entity` is set, this can be in the form
                project/sweep_id and if `api.project` is set
                this can just be the sweep_id.

        Returns:
            A `Sweep` object.
        """
        entity, project, sweep_id = self._parse_path(path)
        if not self._sweeps.get(path):
            self._sweeps[path] = public.Sweep(
                self._service_api,
                entity,
                project,
                sweep_id,
            )
        return self._sweeps[path]

    def _get_sweep(
        self,
        entity: str | None = None,
        project: str | None = None,
        sweep_id: str | None = None,
        order: str | None = None,
        query: Any | None = None,
        **kwargs: Any,
    ) -> public.Sweep | None:
        from .sweeps import _get_sweep

        return _get_sweep(
            self._service_api,
            entity,
            project,
            sweep_id,
            order=order,
            query=query,
            **kwargs,
        )

    @normalize_exceptions
    def artifact_types(
        self,
        project: str | None = None,
        start: str | None = None,
    ) -> ArtifactTypes:
        """Returns a collection of matching artifact types.

        Args:
            project: The project name or path to filter on.
            start: Pagination cursor for resuming a past query, captured
                from a previous paginator's `.cursor` attribute.

        Returns:
            An iterable `ArtifactTypes` object.
        """
        from wandb.sdk.artifacts._validators import is_artifact_registry_project

        from .artifacts import ArtifactTypes

        project_path = project
        entity, project = self._parse_project_path(project_path)
        # If its a Registry project, the entity is considered to be an org instead
        if is_artifact_registry_project(project):
            settings_entity = self.settings["entity"] or self.default_entity
            org = parse_org_from_registry_path(project_path, PathType.PROJECT)
            entity = self._resolve_org_entity_name(
                non_org_entity=settings_entity,
                org_or_entity=org,
            )
        return ArtifactTypes(self._service_api, entity, project, start=start)

    @normalize_exceptions
    def artifact_type(self, type_name: str, project: str | None = None) -> ArtifactType:
        """Returns the matching `ArtifactType`.

        Args:
            type_name: The name of the artifact type to retrieve.
            project: If given, a project name or path to filter on.

        Returns:
            An `ArtifactType` object.
        """
        from wandb.sdk.artifacts._validators import is_artifact_registry_project

        from .artifacts import ArtifactType

        project_path = project
        entity, project = self._parse_project_path(project_path)
        # If its an Registry artifact, the entity is an org instead
        if is_artifact_registry_project(project):
            org = parse_org_from_registry_path(project_path, PathType.PROJECT)
            settings_entity = self.settings["entity"] or self.default_entity
            entity = self._resolve_org_entity_name(
                non_org_entity=settings_entity,
                org_or_entity=org,
            )
        return ArtifactType(self._service_api, entity, project, type_name)

    @normalize_exceptions
    def artifact_collections(
        self,
        project_name: str,
        type_name: str,
        order: str | None = None,
        per_page: int = 50,
        start: str | None = None,
    ) -> ArtifactCollections:
        """Returns a collection of matching artifact collections.

        Args:
            project_name: The name of the project to filter on.
            type_name: The name of the artifact type to filter on.
            order: Optional string to specify the order of the results.
                If prefixed with '+', sorts ascending (default).
                If prefixed with '-', sorts descending.
            per_page: Sets the page size for query pagination.
                Usually there is no reason to change this.
            start: Pagination cursor for resuming a past query, captured
                from a previous paginator's `.cursor` attribute.

        Returns:
            An iterable `ArtifactCollections` object.
        """
        from wandb.sdk.artifacts._validators import is_artifact_registry_project

        from .artifacts import ArtifactCollections

        entity, project = self._parse_project_path(project_name)
        # If iterating through Registry project, the entity is considered to be an org instead
        if is_artifact_registry_project(project):
            org = parse_org_from_registry_path(project_name, PathType.PROJECT)
            settings_entity = self.settings["entity"] or self.default_entity
            entity = self._resolve_org_entity_name(
                non_org_entity=settings_entity,
                org_or_entity=org,
            )
        return ArtifactCollections(
            self._service_api,
            entity,
            project,
            type_name,
            order=order,
            per_page=per_page,
            start=start,
        )

    @normalize_exceptions
    def artifact_collection(self, type_name: str, name: str) -> ArtifactCollection:
        """Returns a single artifact collection by type.

        You can use the returned `ArtifactCollection` object to retrieve
        information about specific artifacts in that collection, and more.

        Args:
            type_name: The type of artifact collection to fetch.
            name: An artifact collection name. Optionally append the entity
                that logged the artifact as a prefix followed by a forward
                slash.

        Returns:
            An `ArtifactCollection` object.

        Examples:
        In the proceeding code snippet "type", "entity", "project", and
        "artifact_name" are placeholders for the collection type, your W&B
        entity, name of the project the artifact is in, and the name of
        the artifact, respectively.

        ```python
        import wandb

        collections = wandb.Api().artifact_collection(
            type_name="type", name="entity/project/artifact_name"
        )

        # Get the first artifact in the collection
        artifact_example = collections.artifacts()[0]

        # Download the contents of the artifact to the specified root directory.
        artifact_example.download()
        ```
        """
        from wandb.sdk.artifacts._validators import is_artifact_registry_project

        from .artifacts import ArtifactCollection

        entity, project, collection_name = self._parse_artifact_path(name)
        # If its an Registry artifact, the entity is considered to be an org instead
        if is_artifact_registry_project(project):
            org = parse_org_from_registry_path(name, PathType.ARTIFACT)
            settings_entity = self.settings["entity"] or self.default_entity
            entity = self._resolve_org_entity_name(
                non_org_entity=settings_entity,
                org_or_entity=org,
            )

        if entity is None:
            raise ValueError(
                "Could not determine entity. Please include the entity as part of the collection name path."
            )

        return ArtifactCollection(
            self._service_api,
            entity,
            project,
            collection_name,
            type_name,
        )

    @normalize_exceptions
    def artifact_versions(self, type_name, name, per_page=50):
        """Deprecated. Use `Api.artifacts(type_name, name)` method instead."""
        warn_and_record_deprecation(
            feature=Deprecated(api__artifact_versions=True),
            message=(
                "Api.artifact_versions(type_name, name) is deprecated, "
                "use Api.artifacts(type_name, name) instead."
            ),
        )
        return self.artifacts(type_name, name, per_page=per_page)

    @normalize_exceptions
    def artifacts(
        self,
        type_name: str,
        name: str,
        order: str | None = None,
        per_page: int = 50,
        tags: list[str] | None = None,
        start: str | None = None,
    ) -> Artifacts:
        """Return an `Artifacts` collection.

        Args:
            type_name: The type of artifacts to fetch.
            name: The artifact's collection name. Optionally append the
                entity that logged the artifact as a prefix followed by
                a forward slash.
            order: Optional string to specify the order of the results.
                If prefixed with '+', sorts ascending (default).
                If prefixed with '-', sorts descending.
            per_page: Sets the page size for query pagination. Usually
                there is no reason to change this.
            tags: Only return artifacts with all of these tags.
            start: Pagination cursor for resuming a past query, captured
                from a previous paginator's `.cursor` attribute.

        Returns:
            An iterable `Artifacts` object.

        Examples:
        In the proceeding code snippet, "type", "entity", "project", and
        "artifact_name" are placeholders for the artifact type, W&B entity,
        name of the project the artifact was logged to,
        and the name of the artifact, respectively.

        ```python
        import wandb

        wandb.Api().artifacts(type_name="type", name="entity/project/artifact_name")
        ```

        Pause iteration and resume later from the same position by saving
        the paginator's `.cursor` and passing it as `start=`:

        ```python
        from itertools import islice

        import wandb

        api = wandb.Api()

        # Consume the first page of results, then save the cursor.
        page_size = 10
        artifacts = api.artifacts(
            type_name="type",
            name="entity/project/artifact_name",
            per_page=page_size,
        )
        first_page = list(islice(artifacts, page_size))

        saved_cursor = artifacts.cursor

        # Later (e.g. in a new process), resume iteration from the saved cursor.
        remaining_artifacts = api.artifacts(
            type_name="type",
            name="entity/project/artifact_name",
            per_page=page_size,
            start=saved_cursor,
        )
        ```
        """
        from wandb.sdk.artifacts._validators import is_artifact_registry_project

        from .artifacts import Artifacts

        entity, project, collection_name = self._parse_artifact_path(name)
        # If its an Registry project, the entity is considered to be an org instead
        if is_artifact_registry_project(project):
            org = parse_org_from_registry_path(name, PathType.ARTIFACT)
            settings_entity = self.settings["entity"] or self.default_entity
            entity = self._resolve_org_entity_name(
                non_org_entity=settings_entity,
                org_or_entity=org,
            )
        return Artifacts(
            self._service_api,
            entity,
            project,
            collection_name,
            type_name,
            order=order,
            per_page=per_page,
            tags=tags,
            start=start,
        )

    @normalize_exceptions
    def _artifact(self, name: str, type: str | None = None) -> Artifact:
        from wandb.sdk.artifacts._validators import (
            FullArtifactPath,
            is_artifact_registry_project,
        )
        from wandb.sdk.artifacts.artifact import Artifact

        if name is None:
            raise ValueError("You must specify name= to fetch an artifact.")
        entity, project, artifact_name = self._parse_artifact_path(name)

        # If its an Registry artifact, the entity is an org instead
        if is_artifact_registry_project(project):
            organization = (
                name.split("/")[0]
                if name.count("/") == 2
                else self.settings["organization"]
            )
            # set entity to match the settings since in above code it was potentially set to an org
            settings_entity = self.settings["entity"] or self.default_entity
            # Registry artifacts are under the org entity. Because we offer a shorthand and alias for this path,
            # we need to fetch the org entity to for the user behind the scenes.
            entity = self._resolve_org_entity_name(
                non_org_entity=settings_entity,
                org_or_entity=organization,
            )

        if entity is None:
            msg = "Could not determine entity. Please include the entity as part of the artifact name path."
            raise ValueError(msg)

        path = FullArtifactPath(prefix=entity, project=project, name=artifact_name)
        artifact = Artifact._from_name(path=path, service_api=self._service_api)
        if type is not None and artifact.type != type:
            msg = f"type {type!r} specified but this artifact is of type {artifact.type!r}"
            raise ValueError(msg)
        return artifact

    def _artifact_from_id(self, artifact_id: str) -> Artifact | None:
        from wandb.sdk.artifacts.artifact import Artifact

        return Artifact._from_id(artifact_id, self._service_api)

    def _set_artifact_save_handle(self, artifact: Artifact, handle: Any) -> None:
        artifact._set_save_handle(handle, self._service_api)

    def _expected_artifact_type(
        self,
        *,
        entity: str,
        project: str,
        name: str,
    ) -> str | None:
        from wandb.sdk.artifacts.artifact import Artifact

        return Artifact._expected_type(entity, project, name, self._service_api)

    @normalize_exceptions
    def artifact(self, name: str, type: str | None = None):
        """Returns a single artifact.

        Args:
            name: The artifact's name. The name of an artifact resembles a
                filepath that consists, at a minimum, the name of the project
                the artifact was logged to, the name of the artifact, and the
                artifact's version or alias. Optionally append the entity that
                logged the artifact as a prefix followed by a forward slash.
                If no entity is specified in the name, the Run or API
                setting's entity is used.
            type: The type of artifact to fetch.

        Returns:
            An `Artifact` object.

        Raises:
            ValueError: If the artifact name is not specified.
            ValueError: If the artifact type is specified but does not
                match the type of the fetched artifact.

        Examples:
        In the following code snippets "entity", "project", "artifact",
        "version", and "alias" are placeholders for your W&B entity, name
        of the project the artifact is in, the name of the artifact,
        and artifact's version, respectively.

        ```python
        import wandb

        # Specify the project, artifact's name, and the artifact's alias
        wandb.Api().artifact(name="project/artifact:alias")

        # Specify the project, artifact's name, and a specific artifact version
        wandb.Api().artifact(name="project/artifact:version")

        # Specify the entity, project, artifact's name, and the artifact's alias
        wandb.Api().artifact(name="entity/project/artifact:alias")

        # Specify the entity, project, artifact's name, and a specific artifact version
        wandb.Api().artifact(name="entity/project/artifact:version")
        ```

        """
        return self._artifact(name=name, type=type)

    @normalize_exceptions
    def job(self, name: str | None, path: str | None = None) -> public.Job:
        """Return a `Job` object.

        Args:
            name: The name of the job.
            path: The root path to download the job artifact.

        Returns:
            A `Job` object.
        """
        if name is None:
            raise ValueError("You must specify name= to fetch a job.")
        elif name.count("/") != 2 or ":" not in name:
            raise ValueError(
                "Invalid job specification. A job must be of the form: <entity>/<project>/<job-name>:<alias-or-version>"
            )
        return public.Job(self, name, path, service_api=self._service_api)

    @normalize_exceptions
    def list_jobs(self, entity: str, project: str) -> list[dict[str, Any]]:
        """Return a list of jobs, if any, for the given entity and project.

        Args:
            entity: The entity for the listed jobs.
            project: The project for the listed jobs.

        Returns:
            A list of matching jobs.
        """
        if entity is None:
            raise ValueError("Specify an entity when listing jobs")
        if project is None:
            raise ValueError("Specify a project when listing jobs")

        query = """
        query ArtifactOfType(
            $entityName: String!,
            $projectName: String!,
            $artifactTypeName: String!,
        ) {
            project(name: $projectName, entityName: $entityName) {
                artifactType(name: $artifactTypeName) {
                    artifactCollections {
                        edges {
                            node {
                                artifacts {
                                    edges {
                                        node {
                                            id
                                            state
                                            aliases {
                                                alias
                                            }
                                            artifactSequence {
                                                name
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
        """

        try:
            artifact_query = self._service_api.execute_graphql(
                query,
                {
                    "projectName": project,
                    "entityName": entity,
                    "artifactTypeName": "job",
                },
            )

            if not artifact_query or not artifact_query["project"]:
                wandb.termerror(
                    f"Project: '{project}' not found in entity: '{entity}' or access denied."
                )
                return []

            if artifact_query["project"]["artifactType"] is None:
                return []

            artifacts = artifact_query["project"]["artifactType"][
                "artifactCollections"
            ]["edges"]

            return [x["node"]["artifacts"] for x in artifacts]
        except WandbApiFailedError:
            return []

    @normalize_exceptions
    def artifact_exists(self, name: str, type: str | None = None) -> bool:
        """Whether an artifact version exists within the specified project and entity.

        Args:
            name: The name of artifact. Add the artifact's entity and project
                as a prefix. Append the version or the alias of the artifact
                with a colon. If the entity or project is not specified,
                W&B uses override parameters if populated. Otherwise, the
                entity is pulled from the user settings and the project is
                set to "Uncategorized".
            type: The type of artifact.

        Returns:
            True if the artifact version exists, False otherwise.

        Examples:
        In the proceeding code snippets "entity", "project", "artifact",
        "version", and "alias" are placeholders for your W&B entity, name of
        the project the artifact is in, the name of the artifact, and
        artifact's version, respectively.

        ```python
        import wandb

        wandb.Api().artifact_exists("entity/project/artifact:version")
        wandb.Api().artifact_exists("entity/project/artifact:alias")
        ```

        """
        try:
            self._artifact(name, type)
        except wandb.errors.CommError as e:
            if _is_service_api_transport_error(e.exc):
                raise
            return False
        return True

    @normalize_exceptions
    def artifact_collection_exists(self, name: str, type: str) -> bool:
        """Whether an artifact collection exists within a specified project and entity.

        Args:
            name: An artifact collection name. Optionally append the
                entity that logged the artifact as a prefix followed by
                a forward slash. If entity or project is not specified,
                infer the collection from the override params if they exist.
                Otherwise, entity is pulled from the user settings and project
                will default to "uncategorized".
            type: The type of artifact collection.

        Returns:
            True if the artifact collection exists, False otherwise.

        Examples:
        In the proceeding code snippet "type", and "collection_name" refer to the type
        of the artifact collection and the name of the collection, respectively.

        ```python
        import wandb

        wandb.Api.artifact_collection_exists(type="type", name="collection_name")
        ```
        """
        try:
            self.artifact_collection(type, name)
        except wandb.errors.CommError as e:
            if _is_service_api_transport_error(e.exc):
                raise
            return False
        return True

    @tracked
    def registries(
        self,
        organization: str | None = None,
        filter: dict[str, Any] | None = None,
        order: str | None = None,
        per_page: int = 100,
        start: str | None = None,
    ) -> Registries:
        """Returns a lazy iterator of `Registry` objects.

        Use the iterator to search and filter registries, collections,
        or artifact versions across your organization's registry. Results are
        fetched lazily as you iterate, so you can stop after any number of
        items—for example, with :func:`itertools.islice`—without requesting
        the rest.

        Args:
            organization: The organization of the registry to fetch.
                If not specified, use the organization specified in the user's settings.
            filter: Optional MongoDB-style filter to apply to each object in the lazy registry iterator.
                Fields available to filter for registries are
                    `name`, `description`, `created_at`, `updated_at`.
                Fields available to filter for collections are
                    `name`, `tag`, `description`, `created_at`, `updated_at`
                Fields available to filter for versions are
                    `tag`, `alias`, `created_at`, `updated_at`, `metadata`
            order: Optional string to specify the order of the results.
                If prefixed with '+', sorts ascending (default).
                If prefixed with '-', sorts descending.
            per_page: Sets the page size for query pagination.
            start: Pagination cursor for resuming a past query, captured
                from a previous paginator's `.cursor` attribute.

        Returns:
            A lazy iterator of `Registry` objects. The returned object supports
            Python's iterator protocol and fetches results lazily as you
            iterate. See https://docs.python.org/3/library/itertools.html.

        Examples:
        Find all registries with the names that contain "model"

        ```python
        import wandb

        api = wandb.Api()  # specify an org if your entity belongs to multiple orgs
        api.registries(filter={"name": {"$regex": "model"}})
        ```

        Find all collections in the registries with the name "my_collection" and the tag "my_tag"

        ```python
        api.registries().collections(filter={"name": "my_collection", "tag": "my_tag"})
        ```

        Find all artifact versions in the registries with a collection name that contains "my_collection" and a version that has the alias "best"

        ```python
        api.registries().collections(
            filter={"name": {"$regex": "my_collection"}}
        ).versions(filter={"alias": "best"})
        ```

        Find all artifact versions in the registries that contain "model" and have the tag "prod" or alias "best"

        ```python
        api.registries(filter={"name": {"$regex": "model"}}).versions(
            filter={"$or": [{"tag": "prod"}, {"alias": "best"}]}
        )
        ```

        Pause iteration and resume later from the same position by saving
        the paginator's `.cursor` and passing it as `start=`:

        ```python
        from itertools import islice

        import wandb

        api = wandb.Api()

        # Consume the first page of results, then save the cursor.
        page_size = 10
        registries = api.registries(per_page=page_size)
        first_page = list(islice(registries, page_size))

        saved_cursor = registries.cursor

        # Later (e.g. in a new process), resume iteration from the saved cursor.
        remaining_registries = api.registries(per_page=page_size, start=saved_cursor)
        ```
        """
        if not self._service_api.feature_enabled(pb.ARTIFACT_REGISTRY_SEARCH):
            raise RuntimeError(
                "Registry search API is not enabled on this wandb server version."
                + " Please upgrade your server version or contact support"
                + " at support@wandb.com."
            )

        organization = organization or fetch_org_from_settings_or_entity(
            self._service_api, self.settings, self.default_entity
        )
        return Registries(
            self._service_api,
            organization=organization,
            filter=filter,
            order=order,
            per_page=per_page,
            start=start,
        )

    @tracked
    def registry(self, name: str, organization: str | None = None) -> Registry:
        """Return a registry given a registry name.

        Args:
            name: The name of the registry. This is without the `wandb-registry-`
                prefix.
            organization: The organization of the registry.
                If no organization is set in the settings, the organization will be
                fetched from the entity if the entity only belongs to one
                organization.

        Returns:
            A registry object.

        Examples:
        Fetch and update a registry

        ```python
        import wandb

        api = wandb.Api()
        registry = api.registry(name="my-registry", organization="my-org")
        registry.description = "This is an updated description"
        registry.save()
        ```
        """
        if not self._service_api.feature_enabled(pb.ARTIFACT_REGISTRY_SEARCH):
            raise RuntimeError(
                "api.registry() is not enabled on this wandb server version."
                + " Please upgrade your server version or contact support"
                + " at support@wandb.com."
            )
        organization = organization or fetch_org_from_settings_or_entity(
            self._service_api, self.settings, self.default_entity
        )
        registry = Registry(
            self._service_api,
            organization,
            self.organization(organization).org_entity.name,
            name,
        )
        registry.load()
        return registry

    @tracked
    def create_registry(
        self,
        name: str,
        visibility: Literal["organization", "restricted"],
        organization: str | None = None,
        description: str | None = None,
        artifact_types: list[str] | None = None,
    ) -> Registry:
        """Create a new registry.

        Args:
            name: The name of the registry. Name must be unique within the organization.
            visibility: The visibility of the registry.
                organization: Anyone in the organization can view this registry. You can
                    edit their roles later from the settings in the UI.
                restricted: Only invited members via the UI can access this registry.
                    Public sharing is disabled.
            organization: The organization of the registry.
                If no organization is set in the settings, the organization will be
                fetched from the entity if the entity only belongs to one organization.
            description: The description of the registry.
            artifact_types: The accepted artifact types of the registry. A type is no
                more than 128 characters and do not include characters `/` or `:`. If
                not specified, all types are accepted.
                Allowed types added to the registry cannot be removed later.

        Returns:
            A registry object.

        Examples:
        ```python
        import wandb

        api = wandb.Api()
        registry = api.create_registry(
            name="my-registry",
            visibility="restricted",
            organization="my-org",
            description="This is a test registry",
            artifact_types=["model"],
        )
        ```
        """
        if not self._service_api.feature_enabled(
            pb.INCLUDE_ARTIFACT_TYPES_IN_REGISTRY_CREATION,
        ):
            raise RuntimeError(
                "create_registry api is not enabled on this wandb server version."
                + " Please upgrade your server version or contact support"
                + " at support@wandb.com."
            )

        organization = organization or fetch_org_from_settings_or_entity(
            self._service_api, self.settings, self.default_entity
        )

        try:
            existing_registry = self.registry(name=name, organization=organization)
        except ValueError:
            existing_registry = None
        if existing_registry:
            raise ValueError(
                f"Registry {name!r} already exists in organization {organization!r},"
                " please use a different name."
            )

        return Registry.create(
            self,
            organization,
            name,
            visibility,
            description,
            artifact_types,
        )

    @normalize_exceptions
    @tracked
    def check_huggingface_source(
        self,
        repo_id: str,
        *,
        revision: str | None = None,
        organization: str | None = None,
        entity: str | None = None,
        token_secret_name: str | None = None,
    ) -> HuggingFaceSource:
        """Check whether a Hugging Face repo can be imported into a registry.

        Args:
            repo_id: The Hugging Face repo id to check, e.g. `"org/name"`.
            revision: A branch, tag or commit on the Hub. The repo's default
                branch is checked if omitted.
            organization: The organization the import would run in. Defaults to
                the configured organization, then the organization of the
                supplied team or the default entity.
            entity: The team whose secrets are consulted when resolving
                `token_secret_name`.
            token_secret_name: The name of a secret holding a Hugging Face
                access token, needed to check gated or private repos.

        Returns:
            A `HuggingFaceSource` describing the check outcome. An `UNKNOWN`
            status means the Hub check was inconclusive. The server can
            still attempt the import.

        Raises:
            CommError: If the organization cannot be found or the server
                rejects the request.

        Examples:
        ```python
        import wandb

        api = wandb.Api()
        source = api.check_huggingface_source("org/model", organization="my-org")
        if source.status == "OK":
            print(source.resolved_revision, source.size_bytes)
        elif source.status == "UNKNOWN":
            print("Could not verify the source.")
        else:
            print("Source rejected:", source.status, source.message)
        ```
        """
        from wandb.apis.public.registries import (
            HuggingFaceSource,
            HuggingFaceSourceFile,
        )
        from wandb.sdk.artifacts._generated import (
            REGISTRY_HUGGING_FACE_SOURCE_GQL,
            RegistryHuggingFaceSource,
        )

        organization = organization or self.settings.get("organization")
        if not organization:
            organization = fetch_org_from_settings_or_entity(
                self._service_api,
                {"entity": entity} if entity else self.settings,
                None if entity else self.default_entity,
            )
        result = self._service_api.execute_graphql(
            REGISTRY_HUGGING_FACE_SOURCE_GQL,
            variables={
                "organization": organization,
                "hfRepoId": repo_id,
                "hfRevision": revision,
                "hfTokenSecretName": token_secret_name,
                "entityName": entity,
            },
            parse=RegistryHuggingFaceSource.model_validate_json,
        )
        if not (org := result.organization):
            raise wandb.errors.CommError(
                f"Organization {organization!r} was not found."
            )
        source = org.registry_hugging_face_source
        return HuggingFaceSource(
            repo_id=repo_id,
            revision=revision,
            status=source.status.value,
            message=source.message,
            resolved_revision=source.resolved_revision,
            size_bytes=source.size_bytes,
            files=tuple(
                HuggingFaceSourceFile(path=f.path, size_bytes=f.size_bytes)
                for f in source.files
            ),
        )

    @normalize_exceptions
    @tracked
    def huggingface_import(self, id: str) -> HuggingFaceImport:
        """Return a handle to a Hugging Face import by ID.

        Args:
            id: The ID of the import, e.g. from `HuggingFaceImport.id`.

        Returns:
            A `HuggingFaceImport` handle, which can be polled with `.wait()`.

        Raises:
            CommError: If no import with the given ID exists or the request
                fails.

        Examples:
        ```python
        import wandb

        api = wandb.Api()
        api.huggingface_import("aW1wb3J0OjEyMw==").wait()
        ```
        """
        from wandb.apis.public.registries import HuggingFaceImport

        return HuggingFaceImport._from_id(self._service_api, id)

    @normalize_exceptions
    @tracked
    def huggingface_imports(
        self,
        organization: str | None = None,
        *,
        states: list[HuggingFaceImportState] | None = None,
        include_deleted: bool = False,
        per_page: int = 50,
        start: str | None = None,
    ) -> HuggingFaceImports:
        """Return a lazy iterator of your Hugging Face imports in the organization.

        List pages omit events and error details. For failed and stopped imports,
        reading `error_code` or `error_message` loads both with a single request.

        Args:
            organization: The organization to list imports for. If not given,
                the organization is resolved from the settings or the default
                entity.
            states: Only return imports in these states, e.g. `["RUNNING"]`.
            include_deleted: Also return soft-deleted imports.
            per_page: The number of results to fetch per page.
                Usually there is no reason to change this.
            start: Pagination cursor for resuming a past query, captured
                from a previous paginator's `.cursor` attribute.

        Returns:
            A lazy iterator of `HuggingFaceImport` objects. See
            `Api.registries()` for how to paginate it.

        Examples:
        ```python
        import wandb

        api = wandb.Api()
        for imp in api.huggingface_imports(organization="my-org", states=["RUNNING"]):
            print(imp.id, imp.repo_id, imp.phase)
        ```
        """
        from wandb.apis.public.registries import HuggingFaceImports

        organization = organization or fetch_org_from_settings_or_entity(
            self._service_api, self.settings, self.default_entity
        )
        variables = {
            "organization": organization,
            "states": states,
            "includeDeleted": include_deleted,
        }
        return HuggingFaceImports(
            self._service_api, variables=variables, per_page=per_page, start=start
        )

    @tracked
    def integrations(
        self,
        entity: str | None = None,
        *,
        per_page: int = 50,
        start: str | None = None,
    ) -> Iterator[Integration]:
        """Return an iterator of all integrations for an entity.

        Args:
            entity: The entity (e.g. team name) for which to
                fetch integrations.  If not provided, the user's default entity
                will be used.
            per_page: Number of integrations to fetch per page.
                Defaults to 50.  Usually there is no reason to change this.

        Yields:
            Iterator[SlackIntegration | WebhookIntegration]: An iterator of any supported integrations.
        """
        from wandb.apis.public.integrations import Integrations

        variables = {"entity": entity or self.default_entity}
        return Integrations(
            self._service_api, variables=variables, per_page=per_page, start=start
        )

    @tracked
    def webhook_integrations(
        self, entity: str | None = None, *, per_page: int = 50, start: str | None = None
    ) -> Iterator[WebhookIntegration]:
        """Returns an iterator of webhook integrations for an entity.

        Args:
            entity: The entity (e.g. team name) for which to
                fetch integrations.  If not provided, the user's default entity
                will be used.
            per_page: Number of integrations to fetch per page.
                Defaults to 50.  Usually there is no reason to change this.

        Yields:
            Iterator[WebhookIntegration]: An iterator of webhook integrations.

        Examples:
        Get all registered webhook integrations for the team "my-team":

        ```python
        import wandb

        api = wandb.Api()
        webhook_integrations = api.webhook_integrations(entity="my-team")
        ```

        Find only webhook integrations that post requests to "https://my-fake-url.com":

        ```python
        webhook_integrations = api.webhook_integrations(entity="my-team")
        my_webhooks = [
            ig
            for ig in webhook_integrations
            if ig.url_endpoint.startswith("https://my-fake-url.com")
        ]
        ```
        """
        from wandb.apis.public.integrations import WebhookIntegrations

        variables = {"entity": entity or self.default_entity}
        return WebhookIntegrations(
            self._service_api, variables=variables, per_page=per_page, start=start
        )

    @tracked
    def slack_integrations(
        self, *, entity: str | None = None, per_page: int = 50, start: str | None = None
    ) -> Iterator[SlackIntegration]:
        """Returns an iterator of Slack integrations for an entity.

        Args:
            entity: The entity (e.g. team name) for which to
                fetch integrations.  If not provided, the user's default entity
                will be used.
            per_page: Number of integrations to fetch per page.
                Defaults to 50.  Usually there is no reason to change this.

        Yields:
            Iterator[SlackIntegration]: An iterator of Slack integrations.

        Examples:
        Get all registered Slack integrations for the team "my-team":

        ```python
        import wandb

        api = wandb.Api()
        slack_integrations = api.slack_integrations(entity="my-team")
        ```

        Find only Slack integrations that post to channel names starting with "team-alerts-":

        ```python
        slack_integrations = api.slack_integrations(entity="my-team")
        team_alert_integrations = [
            ig
            for ig in slack_integrations
            if ig.channel_name.startswith("team-alerts-")
        ]
        ```
        """
        from wandb.apis.public.integrations import SlackIntegrations

        variables = {"entity": entity or self.default_entity}
        return SlackIntegrations(
            self._service_api, variables=variables, per_page=per_page, start=start
        )

    @tracked
    def automation(
        self,
        name: str,
        *,
        entity: str | None = None,
    ) -> Automation:
        """Returns the only Automation matching the parameters.

        Args:
            name: The name of the automation to fetch.
            entity: The entity to fetch the automation for.

        Raises:
            ValueError: If zero or multiple Automations match the search criteria.

        Examples:
        Get an existing automation named "my-automation":

        ```python
        import wandb

        api = wandb.Api()
        automation = api.automation(name="my-automation")
        ```

        Get an existing automation named "other-automation", from the entity "my-team":

        ```python
        automation = api.automation(name="other-automation", entity="my-team")
        ```
        """
        return one(
            self.automations(entity=entity, name=name),
            too_short=ValueError("No automations found"),
            too_long=ValueError("Multiple automations found"),
        )

    @tracked
    def automations(
        self,
        entity: str | None = None,
        *,
        name: str | None = None,
        per_page: int = 50,
        start: str | None = None,
    ) -> Iterator[Automation]:
        """Returns an iterator over all Automations that match the given parameters.

        If no parameters are provided, the returned iterator will contain all
        Automations that the user has access to.

        Args:
            entity: The entity to fetch the automations for.
            name: The name of the automation to fetch.
            per_page: The number of automations to fetch per page.
                Defaults to 50.  Usually there is no reason to change this.
            start: Pagination cursor for resuming a past query, captured
                from a previous paginator's `.cursor` attribute.

        Returns:
            A list of automations.

        Examples:
        Fetch all existing automations for the entity "my-team":

        ```python
        import wandb

        api = wandb.Api()
        automations = api.automations(entity="my-team")
        ```
        """
        from wandb.apis.public.automations import (
            Automations,
            EntityAutomations,
            LegacyEntityAutomations,
        )

        kwargs = dict(per_page=per_page, start=start)

        if entity and self._service_api.feature_enabled(pb.QUERY_AUTOMATIONS_ON_ENTITY):
            return EntityAutomations(
                self._service_api,
                entity=entity,
                filter={"name": name} if name else None,
                **kwargs,
            )
        elif entity:
            # TODO: Remove this project-walking fallback once the minimum supported
            # server version is v0.83.0 or newer. That release added `Entity.triggers`
            # (wandb/core#43336).
            return LegacyEntityAutomations(
                self._service_api,
                entity=entity,
                name=name,
                **kwargs,
            )

        # Legacy implementation: walk the viewer's projects for visible automations
        return Automations(self._service_api, name=name, **kwargs)

    @normalize_exceptions
    @tracked
    def create_automation(
        self,
        obj: NewAutomation,
        *,
        fetch_existing: bool = False,
        **kwargs: Unpack[WriteAutomationsKwargs],
    ) -> Automation:
        """Create a new Automation.

        Args:
            obj:
                The automation to create.
            fetch_existing:
                If True, and a conflicting automation already exists, attempt
                to fetch the existing automation instead of raising an error.
            **kwargs:
                Any additional values to assign to the automation before
                creating it.  If given, these will override any values that may
                already be set on the automation:
                - `name`: The name of the automation.
                - `description`: The description of the automation.
                - `enabled`: Whether the automation is enabled.
                - `scope`: The scope of the automation.
                - `event`: The event that triggers the automation.
                - `action`: The action that is triggered by the automation.

        Returns:
            The saved Automation.

        Examples:
        Create a new automation named "my-automation" that sends a Slack notification
        when a run within a specific project logs a metric exceeding a custom threshold:

        ```python
        import wandb
        from wandb.automations import OnRunMetric, RunEvent, SendNotification

        api = wandb.Api()

        project = api.project("my-project", entity="my-team")

        # Use the first Slack integration for the team
        slack_hook = next(api.slack_integrations(entity="my-team"))

        event = OnRunMetric(
            scope=project,
            filter=RunEvent.metric("custom-metric") > 10,
        )
        action = SendNotification.from_integration(slack_hook)

        automation = api.create_automation(
            event >> action,
            name="my-automation",
            description="Send a Slack message whenever 'custom-metric' exceeds 10.",
        )
        ```
        """
        from wandb.automations import Automation
        from wandb.automations._compat import (
            automation_enabled,
            omit_automation_fragments,
        )
        from wandb.automations._generated import CREATE_AUTOMATION_GQL, CreateAutomation
        from wandb.automations._inputs import prepare_to_create

        gql_input = prepare_to_create(obj, **kwargs)

        if not automation_enabled(
            self._service_api,
            scope=(scope := gql_input.scope_type),
            event=(event := gql_input.triggering_event_type),
            action=(action := gql_input.triggered_action_type),
        ):
            msg = (
                f"Automation scope, event, and/or action ({scope.value!r}, {event.value!r}, {action.value!r}) "
                "is not supported on this wandb server version. "
                "Please upgrade your server version, or contact support at support@wandb.com."
            )
            raise UnsupportedError(msg) from None

        variables = {"input": gql_input.model_dump()}

        name = gql_input.name
        try:
            data = self._service_api.execute_graphql(
                CREATE_AUTOMATION_GQL,
                variables=variables,
                omit_fragments=omit_automation_fragments(self._service_api),
                parse=CreateAutomation.model_validate_json,
            )
        except WandbApiFailedError as e:
            status = _api_error_status(e)
            if status == HTTPStatus.CONFLICT.value:
                if fetch_existing:
                    wandb.termlog(f"Automation {name!r} exists. Fetching it instead.")
                    return self.automation(name=name)

                raise ValueError(
                    f"Automation {name!r} exists. Unable to create another with the same name."
                ) from None
            raise
        except ValidationError as e:
            msg = f"Invalid response while creating automation {name!r}"
            raise RuntimeError(msg) from e

        if not (result := data.result) or not (trigger := result.trigger):
            msg = f"Empty response while creating automation {name!r}"
            raise RuntimeError(msg)

        return Automation.model_validate(trigger)

    @normalize_exceptions
    @tracked
    def update_automation(
        self,
        obj: Automation,
        *,
        create_missing: bool = False,
        **kwargs: Unpack[WriteAutomationsKwargs],
    ) -> Automation:
        """Update an existing automation.

        Args:
            obj: The automation to update.  Must be an existing automation.
            create_missing (bool):
                If True, and the automation does not exist, create it.
            **kwargs:
                Any additional values to assign to the automation before
                updating it.  If given, these will override any values that may
                already be set on the automation:
                - `name`: The name of the automation.
                - `description`: The description of the automation.
                - `enabled`: Whether the automation is enabled.
                - `scope`: The scope of the automation.
                - `event`: The event that triggers the automation.
                - `action`: The action that is triggered by the automation.

        Returns:
            The updated automation.

        Examples:
        Disable and edit the description of an existing automation ("my-automation"):

        ```python
        import wandb

        api = wandb.Api()

        automation = api.automation(name="my-automation")
        automation.enabled = False
        automation.description = "Kept for reference, but no longer used."

        updated_automation = api.update_automation(automation)
        ```

        OR

        ```python
        import wandb

        api = wandb.Api()

        automation = api.automation(name="my-automation")

        updated_automation = api.update_automation(
            automation,
            enabled=False,
            description="Kept for reference, but no longer used.",
        )
        ```
        """
        from wandb.automations import Automation
        from wandb.automations._compat import (
            automation_enabled,
            omit_automation_fragments,
        )
        from wandb.automations._generated import UPDATE_AUTOMATION_GQL, UpdateAutomation
        from wandb.automations._inputs import prepare_to_update

        gql_input = prepare_to_update(obj, **kwargs)

        if not automation_enabled(
            self._service_api,
            scope=(scope := gql_input.scope_type),
            event=(event := gql_input.triggering_event_type),
            action=(action := gql_input.triggered_action_type),
        ):
            msg = (
                f"Automation scope, event, and/or action ({scope.value!r}, {event.value!r}, {action.value!r}) "
                "is not supported on this wandb server version. "
                "Please upgrade your server version, or contact support at support@wandb.com."
            )
            raise UnsupportedError(msg)

        variables = {"input": gql_input.model_dump()}

        name = gql_input.name
        try:
            data = self._service_api.execute_graphql(
                UPDATE_AUTOMATION_GQL,
                variables=variables,
                omit_fragments=omit_automation_fragments(self._service_api),
                parse=UpdateAutomation.model_validate_json,
            )
        except WandbApiFailedError as e:
            status = _api_error_status(e)
            if status == HTTPStatus.NOT_FOUND.value:
                if create_missing:
                    wandb.termlog(f"Automation {name!r} not found. Creating it.")
                    return self.create_automation(obj)

                raise ValueError(
                    f"Automation {name!r} not found. Unable to edit it."
                ) from e

            # Not a (known) recoverable API error
            wandb.termerror(f"Got API error: {e}")
            raise
        except ValidationError as e:
            msg = f"Invalid response while updating automation {name!r}"
            raise RuntimeError(msg) from e

        if not (result := data.result) or not (trigger := result.trigger):
            msg = f"Empty response while updating automation {name!r}"
            raise RuntimeError(msg)

        return Automation.model_validate(trigger)

    @normalize_exceptions
    @tracked
    def delete_automation(self, obj: Automation | str) -> Literal[True]:
        """Delete an automation.

        Args:
            obj: The automation to delete, or its ID.

        Returns:
            True if the automation was deleted successfully.
        """
        from wandb.automations._generated import DELETE_AUTOMATION_GQL, DeleteAutomation
        from wandb.automations._inputs import extract_id

        id_ = extract_id(obj)

        try:
            data = self._service_api.execute_graphql(
                DELETE_AUTOMATION_GQL,
                variables={"id": id_},
                parse=DeleteAutomation.model_validate_json,
            )
        except ValidationError as e:
            msg = f"Invalid response while deleting automation {id_!r}"
            raise RuntimeError(msg) from e

        if not (result := data.result):
            msg = f"Empty response while deleting automation {id_!r}"
            raise RuntimeError(msg)

        if not (success := result.success):
            raise RuntimeError(f"Failed to delete automation: {id_!r}")

        return success
