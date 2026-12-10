from __future__ import annotations

import json
import pathlib

import pytest
from wandb.cli import cli, leet
from wandb.errors import WandbCoreNotAvailableError
from wandb.sdk.lib import urls

_BASE_URL = "https://api.wandb.ai"


@pytest.fixture
def core_calls(monkeypatch) -> list[list[str]]:
    """Stub out wandb-core and record the arguments it would be invoked with."""
    calls: list[list[str]] = []

    class _StubSettings:
        base_url = _BASE_URL
        _offline = False
        _noop = False
        login_timeout = None

    class _StubSingleton:
        settings = _StubSettings()

    monkeypatch.setattr(leet, "get_core_path", lambda: "wandb-core")
    monkeypatch.setattr(leet, "error_reporting_enabled", lambda: True)
    monkeypatch.setattr(leet, "is_debug", lambda default: False)
    monkeypatch.setattr(leet, "_run_core", lambda args, env=None: calls.append(args))
    monkeypatch.setattr(leet.wandb_setup, "singleton", lambda: _StubSingleton())
    monkeypatch.setattr(leet.wbauth, "authenticate_session", lambda **kwargs: None)

    return calls


@pytest.fixture
def core_unavailable(monkeypatch) -> None:
    """Make wandb-core resolution fail as on an unsupported platform."""

    def raise_unavailable() -> str:
        raise WandbCoreNotAvailableError("wandb-core not found")

    monkeypatch.setattr(leet, "get_core_path", raise_unavailable)


@pytest.mark.parametrize("help_flag", ["--help", "-h"])
def test_leet_help_shows_group_help(runner, core_unavailable, help_flag):
    """Group help lists all subcommands and works without wandb-core."""
    result = runner.invoke(cli.cli, ["leet", help_flag])

    assert result.exit_code == 0
    assert "Lightweight Experiment Exploration Tool" in result.output
    assert "Launch the LEET TUI" in result.output
    assert "Launch the standalone system monitor" in result.output
    assert "Edit LEET configuration" in result.output
    assert "Browse the raw records" in result.output
    assert "wandb-core not found" not in result.output


def test_leet_run_help_shows_run_command(runner):
    result = runner.invoke(cli.cli, ["leet", "run", "--help"])

    assert result.exit_code == 0
    assert "Launch the LEET TUI" in result.output


def test_leet_fails_cleanly_without_core(runner, core_unavailable, tmp_path):
    wandb_dir = tmp_path / "wandb"
    wandb_dir.mkdir()

    result = runner.invoke(cli.cli, ["leet", str(wandb_dir)])

    assert result.exit_code == 1
    assert "Error: wandb-core not found" in result.stderr


def test_leet_defaults_to_run_command(runner, core_calls, tmp_path: pathlib.Path):
    wandb_dir = tmp_path / "wandb"
    wandb_dir.mkdir()

    result = runner.invoke(cli.cli, ["leet", str(wandb_dir)])

    assert result.exit_code == 0
    assert core_calls == [
        ["wandb-core", "leet", "run", "--base-url", _BASE_URL, str(wandb_dir.resolve())]
    ]


@pytest.mark.parametrize("mode_attr", ["_offline", "_noop"])
def test_leet_offline_disables_telemetry(
    runner, core_calls, tmp_path: pathlib.Path, mode_attr: str
):
    wandb_dir = tmp_path / "wandb"
    wandb_dir.mkdir()
    setattr(leet.wandb_setup.singleton().settings, mode_attr, True)

    result = runner.invoke(cli.cli, ["leet", str(wandb_dir)])

    assert result.exit_code == 0
    assert core_calls == [
        ["wandb-core", "leet", "run", "--no-observability", str(wandb_dir.resolve())]
    ]


def test_mcp_execs_core(runner, core_calls):
    result = runner.invoke(cli.cli, ["leet", "mcp"])

    assert result.exit_code == 0
    assert core_calls == [
        ["wandb-core", "mcp", "--base-url", _BASE_URL, "--app-urls", "https://wandb.ai"]
    ]


def test_mcp_passes_the_api_key_only_when_found(runner, core_calls, monkeypatch):
    monkeypatch.delenv("WANDB_API_KEY", raising=False)
    envs: list[dict[str, str]] = []
    monkeypatch.setattr(
        leet,
        "_run_core",
        lambda args, env=None: (core_calls.append(args), envs.append(env)),
    )
    key = "X" * 40
    auths = iter([leet.wbauth.AuthApiKey(host=_BASE_URL, api_key=key), None])
    monkeypatch.setattr(
        leet.wbauth, "authenticate_session", lambda **kwargs: next(auths)
    )
    settings = leet.wandb_setup.singleton().settings
    settings._offline = True
    settings.base_url = urls.DEFAULT_BASE_URL

    assert runner.invoke(cli.cli, ["leet", "mcp"]).exit_code == 0
    assert runner.invoke(cli.cli, ["leet", "mcp"]).exit_code == 0

    assert core_calls[0][:6] == [
        "wandb-core",
        "mcp",
        "--no-observability",
        "--base-url",
        urls.DEFAULT_BASE_URL,
        "--app-urls",
    ]
    assert {"https://wandb.ai", "https://api.wandb.ai"} <= set(
        core_calls[0][6].split(",")
    )
    assert envs[0]["WANDB_API_KEY"] == key
    assert "WANDB_API_KEY" not in envs[1]


@pytest.mark.parametrize(
    ("command", "flags", "path", "core_flags"),
    [
        (["summary"], ["--keys", "acc"], "entity/project/runs/id", ["--keys", "acc"]),
        (
            ["compute", "usage"],
            [
                "--period",
                "2026-10",
                "--basis",
                "associated",
                "--group-by",
                "team,project",
                "--user",
                "alice",
                "--tag",
                "training",
                "--tag",
                "nightly",
                "--device-model",
                "NVIDIA H100",
                "--device-model",
                "NVIDIA A100",
                "--device-type",
                "nvidia_gpu",
                "--device-type",
                "amd_gpu",
                "--compare",
            ],
            "orgs/org",
            [
                "--period",
                "2026-10",
                "--basis",
                "associated",
                "--group-by",
                "team,project",
                "--user",
                "alice",
                "--tag",
                "training",
                "--tag",
                "nightly",
                "--device-model",
                "NVIDIA H100",
                "--device-model",
                "NVIDIA A100",
                "--device-type",
                "nvidia_gpu",
                "--device-type",
                "amd_gpu",
                "--compare",
            ],
        ),
        *[
            (
                ["compute", "usage"],
                [],
                path,
                ["--period", "30d", "--basis", "physical"],
            )
            for path in ("entity", "entity/project", "entity/project/runs/id")
        ],
        (
            ["compute", "drilldown"],
            [
                "--fields",
                "accelerators.nvidia.sm_active_ratio",
                "--bins",
                "20",
                "--device",
                "GPU-1",
                "--start",
                "2026-10-01T00:00:00Z",
                "--end",
                "2026-10-02T00:00:00Z",
            ],
            "entity/project/runs/id",
            [
                "--fields",
                "accelerators.nvidia.sm_active_ratio",
                "--bins",
                "20",
                "--device",
                "GPU-1",
                "--start",
                "2026-10-01T00:00:00Z",
                "--end",
                "2026-10-02T00:00:00Z",
            ],
        ),
    ],
)
def test_leet_query_hands_a_url_to_core(
    runner, core_calls, monkeypatch, command, flags, path, core_flags
):
    key = "X" * 40
    url = f"https://api.forge.coreweave.com/{path}"
    auth = leet.wbauth.AuthApiKey(host=urls.DEFAULT_BASE_URL, api_key=key)
    monkeypatch.setattr(leet.wbauth, "authenticate_session", lambda **kwargs: auth)
    envs: list[dict[str, str]] = []
    monkeypatch.setattr(
        leet,
        "_run_core",
        lambda args, env=None: (core_calls.append(args), envs.append(env)),
    )

    result = runner.invoke(
        cli.cli,
        ["leet", *command, *flags, f"https://wandb.ai/{path}"],
    )

    assert result.exit_code == 0
    assert core_calls == [
        [
            "wandb-core",
            "leet",
            *command,
            "--base-url",
            _BASE_URL,
            *core_flags,
            "--remote-url",
            url,
        ]
    ]
    assert envs[0]["WANDB_API_KEY"] == key

    if command[0] == "compute":
        result = runner.invoke(cli.cli, ["leet", *command, *flags, "./wandb"])
        assert result.exit_code == 1
        assert json.loads(result.stderr)["error"] == "bad_request"
        return

    result = runner.invoke(cli.cli, ["leet", "summary", "--run", "x", url])
    assert result.exit_code == 1
    assert json.loads(result.stderr)["message"] == "run cannot be used with a URL"

    result = runner.invoke(cli.cli, ["leet", "summary", "https://wandb.ai/entity"])
    assert json.loads(result.stderr)["error"] == "bad_request"

    monkeypatch.setattr(leet.wbauth, "authenticate_session", lambda **kwargs: None)
    result = runner.invoke(cli.cli, ["leet", "summary", url])
    assert result.exit_code == 1
    assert json.loads(result.stderr)["error"] == "not_available"


def test_leet_resolves_run_directory(runner, core_calls, tmp_path: pathlib.Path):
    run_dir = tmp_path / "wandb" / "run-20250101_000000-abc123"
    run_dir.mkdir(parents=True)
    run_file = run_dir / "run-abc123.wandb"
    run_file.touch()

    result = runner.invoke(cli.cli, ["leet", str(run_dir)])

    assert result.exit_code == 0
    assert core_calls == [
        [
            "wandb-core",
            "leet",
            "run",
            "--base-url",
            _BASE_URL,
            "--run-file",
            str(run_file.resolve()),
            str((tmp_path / "wandb").resolve()),
        ]
    ]


def test_leet_inspect_resolves_run_directory(
    runner, core_calls, tmp_path: pathlib.Path
):
    run_dir = tmp_path / "wandb" / "run-20250101_000000-abc123"
    run_dir.mkdir(parents=True)
    run_file = run_dir / "run-abc123.wandb"
    run_file.touch()

    result = runner.invoke(cli.cli, ["leet", "inspect", str(run_dir)])

    assert result.exit_code == 0
    assert core_calls == [
        [
            "wandb-core",
            "leet",
            "inspect",
            "--base-url",
            _BASE_URL,
            "--run-file",
            str(run_file.resolve()),
            str((tmp_path / "wandb").resolve()),
        ]
    ]


@pytest.mark.parametrize(
    ("flags", "core_flags"),
    [
        (["--summary", "--json"], ["--summary", "--json"]),
        (["-f", "--idle-timeout", "1m"], ["--follow", "--idle-timeout", "1m"]),
    ],
)
def test_leet_inspect_passes_output_flags(
    runner, core_calls, tmp_path: pathlib.Path, flags, core_flags
):
    wandb_dir = tmp_path / "wandb"
    wandb_dir.mkdir()

    result = runner.invoke(cli.cli, ["leet", "inspect", *flags, str(wandb_dir)])

    assert result.exit_code == 0
    assert core_calls == [
        [
            "wandb-core",
            "leet",
            "inspect",
            "--base-url",
            _BASE_URL,
            *core_flags,
            str(wandb_dir.resolve()),
        ]
    ]


def test_leet_inspect_wandb_dir_uses_latest_run(
    runner, core_calls, tmp_path: pathlib.Path
):
    wandb_dir = tmp_path / "wandb"
    wandb_dir.mkdir()

    result = runner.invoke(cli.cli, ["leet", "inspect", str(wandb_dir)])

    assert result.exit_code == 0
    assert core_calls == [
        [
            "wandb-core",
            "leet",
            "inspect",
            "--base-url",
            _BASE_URL,
            str(wandb_dir.resolve()),
        ]
    ]


def test_leet_history_passes_flags_before_the_run(
    runner, core_calls, tmp_path: pathlib.Path
):
    run_dir = tmp_path / "wandb" / "run-20250101_000000-abc123"
    run_dir.mkdir(parents=True)
    run_file = run_dir / "run-abc123.wandb"
    run_file.touch()

    result = runner.invoke(
        cli.cli,
        ["leet", "history", "--keys", "train/loss,val/*", "--bins", "20", str(run_dir)],
    )

    assert result.exit_code == 0
    assert core_calls == [
        [
            "wandb-core",
            "leet",
            "history",
            "--base-url",
            _BASE_URL,
            "--keys",
            "train/loss,val/*",
            "--bins",
            "20",
            "--run-file",
            str(run_file.resolve()),
            str((tmp_path / "wandb").resolve()),
        ]
    ]

    result = runner.invoke(
        cli.cli, ["leet", "history", "--keys", "train/loss", str(tmp_path / "missing")]
    )

    assert result.exit_code == 1
    assert json.loads(result.stderr)["error"] == "path_not_found"


def test_leet_session_builds_the_request(runner, core_calls, tmp_path: pathlib.Path):
    wandb_dir = tmp_path / "wandb"
    wandb_dir.mkdir()

    result = runner.invoke(
        cli.cli,
        [
            "leet",
            "session",
            str(wandb_dir),
            "runs.select",
            "--params",
            '{"keys": ["a"]}',
        ],
    )

    assert result.exit_code == 0
    request = {
        "jsonrpc": "2.0",
        "id": 1,
        "method": "runs.select",
        "params": {"keys": ["a"]},
    }
    assert core_calls == [
        [
            "wandb-core",
            "leet",
            "session",
            "--base-url",
            _BASE_URL,
            "--request",
            json.dumps(request),
            str(wandb_dir.resolve()),
        ]
    ]


def test_beta_leet_is_an_alias(runner, core_calls, tmp_path: pathlib.Path):
    wandb_dir = tmp_path / "wandb"
    wandb_dir.mkdir()

    result = runner.invoke(cli.cli, ["beta", "leet", str(wandb_dir)])

    assert result.exit_code == 0
    assert "generally available as `wandb leet`" in result.stderr
    assert core_calls == [
        ["wandb-core", "leet", "run", "--base-url", _BASE_URL, str(wandb_dir.resolve())]
    ]


@pytest.mark.parametrize(
    ("url", "path"),
    [
        (
            "https://wandb.ai/entity/project/runs/id?workspace=user",
            "/entity/project/runs/id",
        ),
        (
            "https://forge.coreweave.com/wandb/entity/project/runs/id",
            "/entity/project/runs/id",
        ),
        (
            "https://forge.coreweave.com/api/wandb/entity/project/runs/id",
            "/entity/project/runs/id",
        ),
        ("https://wandb.ai/entity/project/workspace?nw=abc", "/entity/project"),
        ("https://WANDB.AI/entity/project", "/entity/project"),
        ("https://forge.coreweave.com/wandb/entity/project", "/entity/project"),
    ],
)
def test_parse_remote_url_forge(url, path):
    base_url = "https://api.forge.coreweave.com"

    assert leet._parse_remote_url(url) == (base_url, base_url + path)


def test_parse_remote_url_requires_entity_and_project():
    with pytest.raises(ValueError):
        leet._parse_remote_url("https://wandb.ai/entity")
