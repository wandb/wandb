import pytest
import wandb

_WANDB_HEADER_PREFIX = b":W&B\xe1\xbe"


def _transaction_log_version(path: str) -> int:
    with open(path, "rb") as f:
        header = f.read(7)
    assert header[:6] == _WANDB_HEADER_PREFIX
    return header[6]


@pytest.mark.parametrize(
    ("encode_json", "encode_typed", "version"),
    [
        (True, False, 0),
        (False, True, 1),
        (True, True, 0),
    ],
)
def test_transaction_log_history_encoding(
    encode_json: bool,
    encode_typed: bool,
    version: int,
):
    with wandb.init(
        mode="offline",
        settings=wandb.Settings(
            x_history_value_encoding_json=encode_json,
            x_history_value_encoding_typed=encode_typed,
        ),
    ) as run:
        run.log({"metric": 0.5}, step=0)

    assert _transaction_log_version(run.settings.sync_file) == version
