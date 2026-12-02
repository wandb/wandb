import wandb
from click.testing import CliRunner
from wandb.cli import cli

from tests.fixtures.wandb_backend_spy import WandbBackendSnapshot, WandbBackendSpy


def _assert_all_application_headers(
    snapshot: WandbBackendSnapshot,
    run_id: str,
    expected: str,
) -> None:
    gql_headers = snapshot.gql_request_headers()
    assert gql_headers
    for op, headers in gql_headers:
        assert headers.get("x-wandb-application") == expected, (
            f"Bad x-wandb-application header in {op}"
        )

    fs_headers = snapshot.file_stream_headers(run_id=run_id)
    assert fs_headers
    for headers in fs_headers:
        assert headers.get("x-wandb-application") == expected


def test__init__application_header(wandb_backend_spy: WandbBackendSpy):
    with wandb.init() as run:
        pass

    with wandb_backend_spy.freeze() as snapshot:
        _assert_all_application_headers(snapshot, run.id, "wandb-init")


def test__init__custom_application_header(wandb_backend_spy: WandbBackendSpy):
    with wandb.init(settings=wandb.Settings(x_application="custom")) as run:
        pass

    with wandb_backend_spy.freeze() as snapshot:
        _assert_all_application_headers(snapshot, run.id, "custom")


def test__sync__application_header(
    wandb_backend_spy: WandbBackendSpy,
    runner: CliRunner,
):
    with wandb.init(mode="offline") as run:
        pass

    result = runner.invoke(cli.sync, run.sync_dir)

    assert result.exit_code == 0
    with wandb_backend_spy.freeze() as snapshot:
        _assert_all_application_headers(snapshot, run.id, "wandb-sync")


def test__sync__custom_application_header(
    wandb_backend_spy: WandbBackendSpy,
    runner: CliRunner,
):
    with wandb.init(mode="offline") as run:
        pass

    wandb.setup(settings=wandb.Settings(x_application="custom"))
    result = runner.invoke(cli.sync, run.sync_dir)

    assert result.exit_code == 0
    with wandb_backend_spy.freeze() as snapshot:
        _assert_all_application_headers(snapshot, run.id, "custom")
