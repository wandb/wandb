import pytest
import wandb

_WANDB_HEADER_PREFIX = b":W&B\xe1\xbe"


def _transaction_log_version(path: str) -> int:
    with open(path, "rb") as f:
        header = f.read(7)
    assert header[:6] == _WANDB_HEADER_PREFIX
    return header[6]


@pytest.mark.parametrize(
    ("encoding", "version"),
    [
        ("json", 0),
        ("typed", 1),
        ("json,typed", 0),
    ],
)
def test_transaction_log_history_encoding(
    encoding: str,
    version: int,
):
    with wandb.init(
        mode="offline",
        settings=wandb.Settings(x_history_value_encoding=encoding),
    ) as run:
        run.log({"metric": 0.5}, step=0)

    assert _transaction_log_version(run.settings.sync_file) == version
