import unittest.mock

import pytest
from wandb.proto import wandb_eval_table_pb2 as etpb
from wandb.sdk.interface.interface_shared import InterfaceShared


@pytest.fixture
def deliver_upload_eval_table(monkeypatch) -> unittest.mock.MagicMock:
    """The mocked `InterfaceShared.deliver_upload_eval_table`.

    By default, every upload succeeds with fixed evaluation and dataset IDs.
    """
    deliver = unittest.mock.MagicMock()
    deliver.return_value.wait_or.return_value = etpb.UploadEvalTableResponse(
        evaluation_id="evaluation-1",
        evaluation_version_id="evaluation-version-1",
        dataset_id="dataset-1",
        dataset_version_id="dataset-version-1",
    )
    monkeypatch.setattr(InterfaceShared, "deliver_upload_eval_table", deliver)
    return deliver
